# ---------------------------------------------------------------------------
# Instrumental Pipeline: Native ABC Vocal->Ins Transfer + Semantic KTO LoRA
# ---------------------------------------------------------------------------
# Clean-room stdlib implementation compatible with YuE2's two-voice ABC dialect
# (Apache-2.0 official Vocal->Ins semantics) paired with stevensu KTO LoRA.
# Zero PEFT dependency: mutates native nn.Linear weights in-place (FP32 -> BF16)
# with CPU backup and bit-exact restoration so GraphAR CUDA Graphs & GPU
# Snapshots remain 100% intact with zero extra GPU VRAM overhead.

import contextlib
from dataclasses import dataclass, field
from fractions import Fraction
from math import lcm
import struct

_INST_LORA_TARGETS = (
    "self_attn.q_proj",
    "self_attn.k_proj",
    "self_attn.v_proj",
    "self_attn.o_proj",
    "mlp.gate_proj",
    "mlp.up_proj",
    "mlp.down_proj",
)
_INST_LORA_EXPECTED_LAYERS = 28
_INST_LORA_EXPECTED_TENSORS = _INST_LORA_EXPECTED_LAYERS * len(_INST_LORA_TARGETS) * 2

_ABC_VOICES = ("Vocal", "Ins")
_ABC_SECTIONS = frozenset({
    "intro", "verse", "pre-chorus", "chorus", "bridge", "interlude", "outro", "instrumental",
})
_ABC_DURATIONS = frozenset({1, 2, 3, 4, 6, 8, 12, 16, 24, 32, 48})
_ABC_QUALITIES = (
    "", "m", "dim", "aug", "7", "maj7", "m7", "dim7", "m7b5",
    "sus4", "sus2", "6", "m6", "7sus4", "m(maj7)",
)
_ABC_PITCH_RE = r"[A-G](?:bb|##|b|#)?"
_ABC_CHORD_RE = re.compile(
    _ABC_PITCH_RE + "(?:" + "|".join(re.escape(q) for q in _ABC_QUALITIES) + ")(?:/" + _ABC_PITCH_RE + ")?"
)
_ABC_TOKEN_RE = re.compile(
    r'"(?P<chord>[^"\n]*)"|\[K:(?P<key>[^\]\n]+)\]|'
    r"(?P<acc>\^\^|__|\^|_|=)?(?P<note>[A-Ga-gz])"
    r"(?P<oct>[,']*)(?P<duration>[0-9]*)(?P<tie>-?)"
)
_ABC_NATURAL = dict(zip("CDEFGAB", (0, 2, 4, 5, 7, 9, 11)))
_ABC_KEYS = {
    **dict(zip(("Cb", "Gb", "Db", "Ab", "Eb", "Bb", "F", "C", "G", "D", "A", "E", "B", "F#", "C#"), range(-7, 8))),
    **dict(zip(("Abm", "Ebm", "Bbm", "Fm", "Cm", "Gm", "Dm", "Am", "Em", "Bm", "F#m", "C#m", "G#m", "D#m", "A#m"), range(-7, 8))),
}


def build_instrumental_section_lyrics(duration_sec: float) -> str:
    """Section-only planner prompts keep ABC length bounded and prevent runaway vocal planning."""
    dur = float(duration_sec or DEFAULT_DURATION_SEC)
    if dur <= 35.0:
        return "[Intro]\n\n[Chorus]\n\n[Outro]\n"
    if dur <= 75.0:
        return "[Intro]\n\n[Verse]\n\n[Chorus]\n\n[Outro]\n"
    return "[Intro]\n\n[Verse]\n\n[Chorus]\n\n[Verse]\n\n[Chorus]\n\n[Outro]\n"


def _abc_key_accidentals(key: str) -> Dict[str, int]:
    if key not in _ABC_KEYS:
        raise ValueError(f"Unsupported ABC key {key!r}")
    count = _ABC_KEYS[key]
    res = {letter: 0 for letter in _ABC_NATURAL}
    for letter in ("FCGDAEB" if count > 0 else "BEADGCF")[:abs(count)]:
        res[letter] = 1 if count > 0 else -1
    return res


def _abc_meter_value(text: str) -> Tuple[int, int]:
    m = re.fullmatch(r"([1-9][0-9]*)/([1-9][0-9]*)", text)
    if m is None:
        raise ValueError(f"Unsupported ABC meter {text!r}")
    n, d = int(m.group(1)), int(m.group(2))
    if d > 1024 or d & (d - 1) != 0:
        raise ValueError(f"Unsupported ABC meter denominator {d}")
    return n, d


@dataclass
class _AbcVoice:
    meter: Tuple[int, int]
    key: str
    time: Fraction = field(default_factory=lambda: Fraction(0))
    notes: List[List[Any]] = field(default_factory=list)
    bars: List[Tuple[Fraction, Fraction, Tuple[int, int]]] = field(default_factory=list)
    chords: List[Tuple[Fraction, str]] = field(default_factory=list)
    keys: List[Tuple[Fraction, str]] = field(default_factory=list)
    pending: Optional[Tuple[int, int]] = None


@dataclass
class _AbcScore:
    text: str
    unit: Fraction
    bpm: int
    voices: Dict[str, _AbcVoice]
    music_lines: Dict[int, str]


def _parse_abc_bar(body: str, voice: _AbcVoice, unit: Fraction, ctx: str) -> None:
    n, d = voice.meter
    length = Fraction(4 * n, d)
    start = voice.time
    offset = Fraction(0)
    local: Dict[str, int] = {}
    if body == "Z":
        if voice.pending is not None:
            raise ValueError(f"{ctx}: tie enters full-measure rest")
        offset = length
    else:
        pos = 0
        while pos < len(body):
            if body[pos].isspace():
                pos += 1
                continue
            m = _ABC_TOKEN_RE.match(body, pos)
            if m is None:
                raise ValueError(f"{ctx}: unsupported ABC token at {body[pos:pos + 24]!r}")
            pos = m.end()
            chord, inline_key = m.group("chord", "key")
            if offset >= length:
                raise ValueError(f"{ctx}: event past measure end")
            if chord is not None:
                if _ABC_CHORD_RE.fullmatch(chord) is None:
                    raise ValueError(f"{ctx}: unsupported chord {chord!r}")
                voice.chords.append((start + offset, chord))
                continue
            if inline_key is not None:
                _abc_key_accidentals(inline_key)
                voice.key = inline_key
                voice.keys.append((start + offset, inline_key))
                local = {}
                continue
            note, acc, octave, tie = m.group("note", "acc", "oct", "tie")
            units = int(m.group("duration") or "1")
            if units not in _ABC_DURATIONS:
                raise ValueError(f"{ctx}: unsupported duration {units}")
            dur = units * unit * 4
            if offset + dur > length:
                raise ValueError(f"{ctx}: note/rest exceeds bar length")
            if "," in octave and "'" in octave:
                raise ValueError(f"{ctx}: mixed octave marks")
            if note == "z":
                if acc or octave or tie or voice.pending is not None:
                    raise ValueError(f"{ctx}: invalid rest annotation or tie into rest")
            else:
                letter = note.upper()
                written = 60 + _ABC_NATURAL[letter] + (12 if note.islower() else 0)
                written += 12 * (octave.count("'") - octave.count(","))
                alt = local.get(letter, _abc_key_accidentals(voice.key)[letter])
                if acc:
                    alt = {"=": 0, "_": -1, "__": -2, "^": 1, "^^": 2}[acc]
                    local[letter] = alt
                pitch = written + alt
                if voice.pending is not None:
                    old_pitch, old_written = voice.pending
                    if not acc and written == old_written:
                        pitch = old_pitch
                    if pitch != old_pitch:
                        raise ValueError(f"{ctx}: tie pitch mismatch")
                    voice.notes[-1][2] += dur
                else:
                    if not 0 <= pitch <= 127:
                        raise ValueError(f"{ctx}: MIDI pitch out of range")
                    voice.notes.append([start + offset, pitch, dur])
                voice.pending = (pitch, written) if tie else None
            offset += dur
    if offset != length:
        raise ValueError(f"{ctx}: bar duration mismatch ({offset} != {length})")
    voice.bars.append((start, length, voice.meter))
    voice.time += length


def parse_yue2_abc(text: str) -> _AbcScore:
    """Parse YuE2's native two-voice (Vocal + Ins) ABC dialect; fail closed on unsupported syntax."""
    lines = text.splitlines()
    if len(lines) < 12 or lines[0:2] != ["X:1", "T:"] or not lines[2].startswith("M:"):
        raise ValueError("Not a native YuE2 two-voice ABC score")
    meter = _abc_meter_value(lines[2][2:])
    unit_m = re.fullmatch(r"L:1/([1-9][0-9]*)", lines[3])
    if unit_m is None:
        raise ValueError("Invalid L: field")
    denom = int(unit_m.group(1))
    if denom > 1024 or denom & (denom - 1) != 0:
        raise ValueError("Unsupported L: denominator")
    unit = Fraction(1, denom)
    tempo_m = re.fullmatch(r"Q:1/4=([1-9][0-9]*)", lines[4])
    if tempo_m is None:
        raise ValueError("Invalid Q: tempo field")
    expected_v = [
        'V: Vocal clef=treble name="Vocal Melody" snm="Vocal"',
        'V: Ins clef=treble name="Ins Melody" snm="Inst."',
    ]
    if lines[5:7] != expected_v or not lines[7].startswith("K:"):
        raise ValueError("Missing native Vocal/Ins voice definitions or K: header")
    key = lines[7][2:]
    _abc_key_accidentals(key)
    voices = {name: _AbcVoice(meter, key, keys=[(Fraction(0), key)]) for name in _ABC_VOICES}
    music_lines: Dict[int, str] = {}
    cur, grp = 8, 0
    while cur < len(lines):
        while cur < len(lines) and lines[cur].startswith("% "):
            cur += 1
        if cur == len(lines):
            raise ValueError("Dangling section comment")
        grp += 1
        counts: List[int] = []
        for name in _ABC_VOICES:
            ctx = f"group {grp} {name}"
            if cur >= len(lines) or lines[cur] != f"V: {name}":
                raise ValueError(f"{ctx}: expected V: {name}")
            cur += 1
            voice = voices[name]
            seen_fields = set()
            while cur < len(lines) and lines[cur].startswith(("M:", "K:")):
                fname, val = lines[cur].split(":", 1)
                if fname in seen_fields:
                    raise ValueError(f"{ctx}: duplicate {fname}:")
                seen_fields.add(fname)
                if fname == "M":
                    voice.meter = _abc_meter_value(val)
                else:
                    _abc_key_accidentals(val)
                    voice.key = val
                    voice.keys.append((voice.time, val))
                cur += 1
            if cur >= len(lines) or not lines[cur].endswith("|"):
                raise ValueError(f"{ctx}: missing or unterminated music line")
            music_lines[cur] = name
            raw_line = lines[cur]
            cur += 1
            bars: List[str] = []
            for raw_bar in raw_line[:-1].split("|"):
                b = raw_bar.strip()
                if not b:
                    raise ValueError(f"{ctx}: empty measure")
                rm = re.fullmatch(r"Z([2-4])?", b)
                bars.extend(["Z"] * int(rm.group(1) or "1")) if rm else bars.append(b)
            if not 1 <= len(bars) <= 4:
                raise ValueError(f"{ctx}: unexpected measure count {len(bars)}")
            counts.append(len(bars))
            for b in bars:
                _parse_abc_bar(b, voice, unit, f"{ctx} bar {len(voice.bars) + 1}")
        if counts[0] != counts[1]:
            raise ValueError(f"group {grp}: Vocal/Ins bar count mismatch")
    for name, v in voices.items():
        if v.pending is not None:
            raise ValueError(f"{name}: unresolved tie at score end")
    if voices["Ins"].chords or voices["Vocal"].bars != voices["Ins"].bars or voices["Vocal"].keys != voices["Ins"].keys:
        raise ValueError("Vocal/Ins structural grid mismatch")
    return _AbcScore(text, unit, int(tempo_m.group(1)), voices, music_lines)


def _abc_split_lengths(units: Fraction) -> List[int]:
    if units.denominator != 1 or units <= 0:
        raise ValueError(f"Unrepresentable ABC unit count: {units}")
    left = int(units)
    out: List[int] = []
    for part in sorted(_ABC_DURATIONS, reverse=True):
        while left >= part:
            out.append(part)
            left -= part
    return out


def _abc_spell_pitch(pitch: int, key: str, active: Dict[str, int]) -> str:
    sig = _abc_key_accidentals(key)
    prefer_sharp = sum(sig.values()) >= 0
    cands = []
    for letter, pc in _ABC_NATURAL.items():
        for alt in (-1, 0, 1):
            base = pitch - alt - 60 - pc
            if base % 12:
                continue
            octv = base // 12
            rank = (alt != sig[letter], abs(alt), (alt < 0) if prefer_sharp else (alt > 0))
            cands.append((rank, letter, alt, octv))
    _, letter, alt, octv = min(cands)
    acc = ""
    if alt != active.get(letter, sig[letter]):
        acc = {-1: "_", 0: "=", 1: "^"}[alt]
        active[letter] = alt
    name = letter + "," * (-octv) if octv < 0 else (letter if octv == 0 else letter.lower() + "'" * (octv - 1))
    return acc + name


def _abc_compress_bars(bars: List[str]) -> str:
    res: List[str] = []
    idx = 0
    while idx < len(bars):
        if bars[idx] != "Z":
            res.append(bars[idx] + "|")
            idx += 1
            continue
        end = idx + 1
        while end < len(bars) and bars[end] == "Z":
            end += 1
        cnt = end - idx
        res.append("Z" + (str(cnt) if cnt > 1 else "") + "|")
        idx = end
    return "".join(res)


def _subtract_note_intervals(start: Fraction, dur: Fraction, occupied: List[Tuple[Fraction, Fraction]]) -> List[Tuple[Fraction, Fraction]]:
    pieces = [(start, start + dur)]
    for left, right in occupied:
        nxt: List[Tuple[Fraction, Fraction]] = []
        for a, b in pieces:
            if right <= a or left >= b:
                nxt.append((a, b))
            else:
                if a < left:
                    nxt.append((a, left))
                if right < b:
                    nxt.append((right, b))
        pieces = nxt
    return pieces


def extract_abc_lyric_tags(abc_text: str) -> str:
    labels = [ln[2:].strip() for ln in str(abc_text or "").splitlines() if ln.startswith("% ") and ln[2:].strip()]
    return ("\n\n".join("[" + x.title() + "]" for x in labels) + "\n") if labels else "[Instrumental]\n"


def convert_abc_vocal_to_ins(text: str, *, keep_chords: bool = True) -> Tuple[str, Dict[str, Any]]:
    """Deterministically move all V: Vocal melody notes to V: Ins while preserving chords, meter, key & tempo."""
    if not isinstance(text, str) or not text.strip():
        raise ValueError("Empty ABC score")
    src = parse_yue2_abc(text)
    vocal, ins = src.voices["Vocal"], src.voices["Ins"]
    if not vocal.notes and not ins.notes:
        raise ValueError("ABC score contains no sounding notes")

    occupied = [(t, t + d) for t, _, d in vocal.notes]
    merged: List[Tuple[Fraction, int, Fraction]] = [(t, p, d) for t, p, d in vocal.notes]
    for st, pitch, dur in ins.notes:
        for a, b in _subtract_note_intervals(st, dur, occupied):
            merged.append((a, pitch, b - a))
    merged.sort()

    # Map `% <section>` comments to bar-start quarter times.
    sec_starts: Dict[Fraction, str] = {}
    bar_cur, pending_sec = 0, None
    for line_idx, raw_ln in enumerate(text.splitlines()):
        if raw_ln.startswith("% "):
            lbl = raw_ln[2:].strip()
            if lbl not in _ABC_SECTIONS:
                raise ValueError(f"Unknown section label {lbl!r}")
            pending_sec = lbl
        if src.music_lines.get(line_idx) != "Vocal":
            continue
        if pending_sec is not None:
            sec_starts[vocal.bars[bar_cur][0]] = pending_sec
            pending_sec = None
        for b in raw_ln[:-1].split("|"):
            rm = re.fullmatch(r"Z([2-4])?", b.strip())
            bar_cur += int(rm.group(1) or "1") if rm else 1

    bar_starts = {s for s, _, _ in vocal.bars}
    if any(when not in bar_starts for when, _ in vocal.keys):
        raise ValueError("Mid-bar key change unsupported by automatic Vocal->Ins transfer")

    unit_denom = 32
    bar_defs: List[Dict[str, Any]] = []
    cur_sec: Optional[str] = None
    for start, length, (n, d) in vocal.bars:
        key = next(k for t, k in reversed(vocal.keys) if t <= start)
        if start in sec_starts:
            cur_sec = sec_starts[start]
        unit_denom = lcm(unit_denom, 4 * d)
        bar_defs.append({"start": start, "end": start + length, "meter": f"{n}/{d}", "key": key, "section": cur_sec})

    for st, _, dur in merged:
        unit_denom = lcm(unit_denom, (st / 4).denominator, (dur / 4).denominator)
    chords: List[Tuple[Fraction, str]] = []
    if keep_chords:
        for when, sym in vocal.chords:
            if chords and chords[-1][0] == when:
                if chords[-1][1] != sym:
                    raise ValueError("Conflicting chord symbols at same onset")
                continue
            chords.append((when, sym))
            unit_denom = lcm(unit_denom, (when / 4).denominator)
    if unit_denom > 1024 or unit_denom & (unit_denom - 1) != 0:
        raise ValueError("Converted score requires non-power-of-two grid")

    unit_q = Fraction(4, unit_denom)
    ins_bars: List[str] = []
    voc_bars: List[str] = []
    for bd in bar_defs:
        s, e = bd["start"], bd["end"]
        evs = [x for x in merged if x[0] < e and x[0] + x[2] > s]
        pieces, pos, active = [], s, {}
        for onset, pitch, dur in evs:
            a, b = max(s, onset), min(e, onset + dur)
            if a > pos:
                pieces.extend("z" + (str(u) if u != 1 else "") for u in _abc_split_lengths((a - pos) / unit_q))
            parts = _abc_split_lengths((b - a) / unit_q)
            for pi, u in enumerate(parts):
                tie = "-" if pi < len(parts) - 1 or b < onset + dur else ""
                pieces.append(_abc_spell_pitch(pitch, bd["key"], active) + (str(u) if u != 1 else "") + tie)
            pos = b
        if pos < e:
            pieces.extend("z" + (str(u) if u != 1 else "") for u in _abc_split_lengths((e - pos) / unit_q))
        ins_bars.append("".join(pieces) if evs else "Z")

        cur_ch = next((sym for when, sym in reversed(chords) if when <= s), None)
        changes = [(s, cur_ch)] + [(when, sym) for when, sym in chords if s < when < e]
        chunks: List[str] = []
        for ci, (when, sym) in enumerate(changes):
            stop = changes[ci + 1][0] if ci + 1 < len(changes) else e
            chunks.append(f'"{sym}"' if sym else "")
            chunks.extend("z" + (str(u) if u != 1 else "") for u in _abc_split_lengths((stop - when) / unit_q))
        voc_bars.append("".join(chunks) if any(sym for _, sym in changes) else "Z")

    out_lines = [
        "X:1", "T:", f"M:{bar_defs[0]['meter']}", f"L:1/{unit_denom}", f"Q:1/4={src.bpm}",
        'V: Vocal clef=treble name="Vocal Melody" snm="Vocal"',
        'V: Ins clef=treble name="Ins Melody" snm="Inst."',
        f"K:{bar_defs[0]['key']}",
    ]
    idx = 0
    while idx < len(bar_defs):
        bd = bar_defs[idx]
        prev = bar_defs[idx - 1] if idx else bd
        end = idx + 1
        while end < len(bar_defs) and end - idx < 4 and all(
            bar_defs[end][k] == bd[k] for k in ("meter", "key", "section")
        ):
            end += 1
        if bd["section"] is not None and (idx == 0 or bd["section"] != prev["section"]):
            out_lines.append("% " + bd["section"])
        for vname, rendered in (("Vocal", voc_bars), ("Ins", ins_bars)):
            out_lines.append("V: " + vname)
            if bd["meter"] != prev["meter"]:
                out_lines.append("M:" + bd["meter"])
            if bd["key"] != prev["key"]:
                out_lines.append("K:" + bd["key"])
            out_lines.append(_abc_compress_bars(rendered[idx:end]))
        idx = end

    converted = "\n".join(out_lines) + "\n"
    parsed = parse_yue2_abc(converted)
    if parsed.voices["Vocal"].notes or [tuple(x) for x in parsed.voices["Ins"].notes] != merged:
        raise ValueError("Vocal->Ins ABC roundtrip verification failed")

    return converted, {
        "vocal_notes_before": len(vocal.notes),
        "vocal_notes_after": 0,
        "ins_notes_before": len(ins.notes),
        "ins_notes_after": len(merged),
        "has_chords": bool(parsed.voices["Vocal"].chords),
        "bars": len(parsed.voices["Ins"].bars),
        "nominal_seconds": round(float(parsed.voices["Ins"].time * 60 / parsed.bpm), 2),
    }


def _count_safetensors_tensors(path: Path) -> int:
    with path.open("rb") as f:
        hdr_len = struct.unpack("<Q", f.read(8))[0]
        hdr = json.loads(f.read(hdr_len).decode("utf-8"))
    return sum(1 for k in hdr.keys() if k != "__metadata__")


def sync_instrumental_lora_weights() -> Dict[str, Any]:
    """Pure-CPU download & SHA-256 verification of YuE2 semantic instrumental KTO LoRA (~66.5 MiB)."""
    if not INSTRUMENTAL_LORA_ENABLED:
        return {"enabled": False}
    from huggingface_hub import hf_hub_download

    dst = Path(INSTRUMENTAL_LORA_PATH)
    dst.parent.mkdir(parents=True, exist_ok=True)
    t0 = time.perf_counter()
    if dst.is_file() and dst.stat().st_size > 0:
        existing_sha = _sha256_file(dst)
        if not INSTRUMENTAL_LORA_SHA256 or existing_sha == INSTRUMENTAL_LORA_SHA256:
            tensors = _count_safetensors_tensors(dst)
            if tensors == _INST_LORA_EXPECTED_TENSORS:
                return {
                    "enabled": True,
                    "cached": True,
                    "path": str(dst),
                    "sha256": existing_sha,
                    "tensors": tensors,
                    "elapsed_s": round(time.perf_counter() - t0, 2),
                }

    print(f"[yue2][download] syncing instrumental LoRA {INSTRUMENTAL_LORA_REPO}/{INSTRUMENTAL_LORA_FILE}...", flush=True)
    src = Path(hf_hub_download(repo_id=INSTRUMENTAL_LORA_REPO, filename=INSTRUMENTAL_LORA_FILE))
    tmp = dst.with_suffix(".safetensors.tmp")
    shutil.copy2(src, tmp)
    got_sha = _sha256_file(tmp)
    if INSTRUMENTAL_LORA_SHA256 and got_sha != INSTRUMENTAL_LORA_SHA256:
        tmp.unlink(missing_ok=True)
        raise RuntimeError(f"Instrumental LoRA SHA-256 mismatch: got {got_sha[:12]} expected {INSTRUMENTAL_LORA_SHA256[:12]}")
    tensors = _count_safetensors_tensors(tmp)
    if tensors != _INST_LORA_EXPECTED_TENSORS:
        tmp.unlink(missing_ok=True)
        raise RuntimeError(f"Instrumental LoRA tensor count mismatch: got {tensors} expected {_INST_LORA_EXPECTED_TENSORS}")
    os.replace(tmp, dst)
    weights_vol.commit()
    return {
        "enabled": True,
        "cached": False,
        "path": str(dst),
        "size_mib": round(dst.stat().st_size / (1024.0 * 1024.0), 2),
        "sha256": got_sha,
        "tensors": tensors,
        "elapsed_s": round(time.perf_counter() - t0, 2),
    }


def load_instrumental_lora_cpu(
    path: Union[Path, str] = INSTRUMENTAL_LORA_PATH,
) -> Tuple[Optional[List[Tuple[int, str, Any, Any]]], float]:
    """Load KTO LoRA A/B weights into CPU RAM (zero GPU VRAM) so GPU Snapshot captures them ready."""
    if not INSTRUMENTAL_LORA_ENABLED:
        return None, 0.0
    fp = Path(path)
    if not fp.is_file() or fp.stat().st_size <= 0:
        print(
            "[yue2] instrumental LoRA absent on Volume; run download_weights to enable semantic LoRA "
            "(ABC Vocal->Ins conversion remains active)",
            flush=True,
        )
        return None, 0.0
    if INSTRUMENTAL_LORA_SHA256:
        got_sha = _sha256_file(fp)
        if got_sha != INSTRUMENTAL_LORA_SHA256:
            raise RuntimeError(f"Instrumental LoRA SHA-256 mismatch on boot: {got_sha[:12]}")
    from safetensors import safe_open

    with safe_open(str(fp), framework="pt", device="cpu") as f:
        raw_meta = f.metadata() or {}
        tensors = {k: f.get_tensor(k) for k in f.keys()}

    meta = json.loads(raw_meta.get("yue2_lora_meta", "{}")) if raw_meta.get("yue2_lora_meta") else {}
    scale = float(meta.get("alpha", 32.0)) / float(meta.get("rank", 16))
    entries: List[Tuple[int, str, Any, Any]] = []
    for layer_idx in range(_INST_LORA_EXPECTED_LAYERS):
        for target in _INST_LORA_TARGETS:
            prefix = f"model.layers.{layer_idx}.{target}"
            entries.append((layer_idx, target, tensors[f"{prefix}.lora_a"], tensors[f"{prefix}.lora_b"]))
    if len(entries) * 2 != len(tensors):
        raise RuntimeError(f"Instrumental LoRA layout mismatch: consumed {len(entries) * 2} of {len(tensors)}")
    return entries, scale


@contextlib.contextmanager
def apply_lora_inplace(
    model: Any,
    entries: Optional[List[Tuple[int, str, Any, Any]]],
    scale: float,
):
    """Apply FP32->BF16 LoRA deltas in-place to native nn.Linear with CPU backup & bit-exact restoration."""
    if not entries:
        yield
        return
    import torch
    import torch.nn as nn

    t0 = time.perf_counter()
    originals_cpu: List[Tuple[Any, Any]] = []
    with torch.no_grad():
        for layer_idx, target, a_cpu, b_cpu in entries:
            parent, child = target.split(".")
            linear = getattr(getattr(model.model.layers[layer_idx], parent), child)
            if type(linear) is not nn.Linear:
                raise TypeError(f"Expected plain nn.Linear at layer {layer_idx}.{target}, got {type(linear)}")
            dev = linear.weight.device
            dtype = linear.weight.dtype
            originals_cpu.append((linear, linear.weight.data.detach().cpu().clone()))
            delta = (b_cpu.to(device=dev, dtype=torch.float32) @ a_cpu.to(device=dev, dtype=torch.float32)) * scale
            linear.weight.data.copy_((linear.weight.data.float() + delta).to(dtype))
            del delta
    print(f"[yue2][lora] applied {len(originals_cpu)} AR projections (scale={scale}) in {(time.perf_counter() - t0) * 1000:.0f}ms", flush=True)
    try:
        yield
    finally:
        with torch.no_grad():
            for linear, orig_cpu in originals_cpu:
                linear.weight.data.copy_(orig_cpu.to(device=linear.weight.device, dtype=linear.weight.dtype))
        originals_cpu.clear()
        if torch.cuda.is_available():
            torch.cuda.empty_cache()
