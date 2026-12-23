# ---------------------------------------------------------------------------
# Audio Sniffing, Exact Decoded Duration Probing & 8-Format Fault-Isolated Parsers
# ---------------------------------------------------------------------------


def detect_audio_magic(head: bytes) -> Optional[Tuple[str, str]]:
    """Return (format_name, ext) from real magic bytes, ignoring client filename/MIME."""
    if not head:
        return None
    if len(head) >= 12 and head[0:4] == b"RIFF" and head[8:12] == b"WAVE":
        return ("wav", ".wav")
    if len(head) >= 4 and head[0:4] == b"fLaC":
        return ("flac", ".flac")
    if len(head) >= 3 and head[0:3] == b"ID3":
        return ("mp3", ".mp3")
    i = 0
    while i < len(head) and i < 4096 and head[i] == 0:
        i += 1
    if len(head) - i >= 4 and head[i] == 0xFF and (head[i + 1] & 0xE0) == 0xE0:
        version = (head[i + 1] >> 3) & 0x03
        layer = (head[i + 1] >> 1) & 0x03
        bitrate_idx = (head[i + 2] >> 4) & 0x0F
        sr_idx = (head[i + 2] >> 2) & 0x03
        if version != 1 and layer != 0 and bitrate_idx not in (0, 15) and sr_idx != 3:
            return ("mp3", ".mp3")
    return None


def normalize_output_formats(raw: Any) -> List[str]:
    if raw is None or raw == "":
        return list(KNOWN_OUTPUT_FORMATS)
    if isinstance(raw, str):
        try:
            parsed = json.loads(raw)
        except Exception as exc:
            raise ValueError("output_formats must be a valid JSON string array") from exc
    elif isinstance(raw, list):
        parsed = raw
    else:
        raise ValueError("output_formats must be a JSON string array")
    if not isinstance(parsed, list) or len(parsed) == 0:
        raise ValueError("output_formats must be a non-empty array")
    seen = set()
    out: List[str] = []
    for item in parsed:
        if not isinstance(item, str) or not item.strip():
            raise ValueError("output_formats items must be non-empty strings")
        fmt = item.strip()
        if fmt in seen:
            raise ValueError(f"duplicate output format '{fmt}'")
        if fmt not in KNOWN_OUTPUT_FORMATS:
            raise ValueError(f"unsupported output format '{fmt}'")
        seen.add(fmt)
        out.append(fmt)
    return out


def probe_decoded_duration_ms(audio_path: Union[Path, str]) -> int:
    """Decode full audio stream via ffmpeg PCM to get exact duration_ms (first sample = 0, silence preserved)."""
    p = str(audio_path)
    probe = subprocess.run(
        [
            "ffprobe",
            "-v",
            "error",
            "-select_streams",
            "a:0",
            "-show_entries",
            "stream=sample_rate,channels",
            "-of",
            "json",
            p,
        ],
        capture_output=True,
        text=True,
        timeout=30,
        check=False,
    )
    if probe.returncode != 0:
        raise ValueError("audio_decode_failed")
    info = json.loads(probe.stdout or "{}")
    streams = info.get("streams") or []
    if not streams:
        raise ValueError("audio_decode_failed")
    sr = int(streams[0].get("sample_rate") or 0)
    ch = int(streams[0].get("channels") or 0)
    if sr <= 0 or ch <= 0:
        raise ValueError("audio_decode_failed")

    proc = subprocess.Popen(
        [
            "ffmpeg",
            "-v",
            "error",
            "-nostdin",
            "-i",
            p,
            "-map",
            "0:a:0",
            "-f",
            "s16le",
            "-acodec",
            "pcm_s16le",
            "pipe:1",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    total_bytes = 0
    assert proc.stdout is not None
    while True:
        chunk = proc.stdout.read(65536)
        if not chunk:
            break
        total_bytes += len(chunk)
    stderr_out = proc.stderr.read() if proc.stderr is not None else b""
    rc = proc.wait(timeout=120)
    if rc != 0 or total_bytes <= 0:
        raise ValueError(f"audio_decode_failed: {stderr_out.decode('utf-8', 'ignore')[:120]}")

    bytes_per_frame = ch * 2
    decoded_frames = total_bytes // bytes_per_frame
    duration_ms = int(round(decoded_frames * 1000.0 / float(sr)))
    if duration_ms <= 0:
        raise ValueError("audio_decode_failed")
    return duration_ms


def _parse_meter_token(tok: str) -> Optional[List[int]]:
    clean = str(tok or "").strip()
    m = re.fullmatch(r"(\d{1,2})\s*/\s*(\d{1,2})", clean)
    if not m:
        return None
    num, den = int(m.group(1)), int(m.group(2))
    if num <= 0 or den <= 0 or den not in (1, 2, 4, 8, 16, 32):
        return None
    return [num, den]


def _extract_events_meters(events_data: Any) -> List[Tuple[int, List[int]]]:
    """Extract optional (time_ms, [num, den]) meter changes from events.json when present."""
    if not isinstance(events_data, dict):
        return []
    out: List[Tuple[int, List[int]]] = []
    for key in ("time_signatures", "meters", "meter_changes"):
        raw = events_data.get(key)
        if not isinstance(raw, list):
            continue
        for item in raw:
            if not isinstance(item, dict):
                continue
            t_ms: Optional[int] = None
            if item.get("time_ms") is not None:
                t_ms = int(round(float(item["time_ms"])))
            elif item.get("time") is not None:
                t_ms = int(round(float(item["time"]) * 1000.0))
            meter: Optional[List[int]] = None
            if isinstance(item.get("meter"), list) and len(item["meter"]) == 2:
                meter = _parse_meter_token(f"{item['meter'][0]}/{item['meter'][1]}")
            elif item.get("numerator") and item.get("denominator"):
                meter = _parse_meter_token(f"{item['numerator']}/{item['denominator']}")
            elif isinstance(item.get("label"), str):
                meter = _parse_meter_token(item["label"])
            if t_ms is not None and meter is not None:
                out.append((max(0, t_ms), meter))
    out.sort(key=lambda pair: pair[0])
    return out


def parse_beats_and_downbeats(
    beat_lab_path: Path,
    downbeat_lab_path: Optional[Path],
    duration_ms: int,
    *,
    events_data: Any = None,
) -> Tuple[List[Dict[str, Any]], List[int]]:
    """Parse beat.lab + downbeat.lab into strictly increasing beats[] and synchronized downbeats_ms[]."""
    if not beat_lab_path.is_file():
        raise FileNotFoundError("beat.lab missing")

    raw_beats: List[Tuple[int, Optional[int], Optional[List[int]]]] = []
    for line in beat_lab_path.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        parts = s.split()
        try:
            t_ms = int(round(float(parts[0]) * 1000.0))
        except ValueError:
            continue
        if t_ms < 0 or t_ms >= duration_ms:
            continue
        bib: Optional[int] = None
        meter: Optional[List[int]] = None
        if len(parts) >= 4:
            # Native SheetSage2 4-column TSV: time_sec, beat_in_bar, meter_num, meter_den.
            try:
                cand_bib = int(float(parts[1]))
                cand_num = int(float(parts[2]))
                cand_den = int(float(parts[3]))
                if cand_bib >= 1:
                    bib = cand_bib
                if cand_num > 0 and cand_den in (1, 2, 4, 8, 16, 32):
                    meter = [cand_num, cand_den]
            except ValueError:
                pass
        if bib is None and meter is None:
            for tok in parts[1:]:
                parsed_meter = _parse_meter_token(tok)
                if parsed_meter is not None:
                    meter = parsed_meter
                elif bib is None:
                    try:
                        cand = int(float(tok))
                        if cand >= 1:
                            bib = cand
                    except ValueError:
                        pass
        raw_beats.append((t_ms, bib, meter))

    raw_downbeats: List[Tuple[int, Optional[List[int]]]] = []
    if downbeat_lab_path is not None and downbeat_lab_path.is_file():
        for line in downbeat_lab_path.read_text(encoding="utf-8").splitlines():
            s = line.strip()
            if not s or s.startswith("#"):
                continue
            parts = s.split()
            try:
                t_ms = int(round(float(parts[0]) * 1000.0))
            except ValueError:
                continue
            if t_ms < 0 or t_ms >= duration_ms:
                continue
            meter = None
            for tok in parts[1:]:
                parsed_meter = _parse_meter_token(tok)
                if parsed_meter is not None:
                    meter = parsed_meter
            raw_downbeats.append((t_ms, meter))

    # Deduplicate beats by strictly increasing time_ms.
    by_time: Dict[int, Dict[str, Any]] = {}
    for t_ms, bib, meter in sorted(raw_beats, key=lambda x: x[0]):
        if t_ms not in by_time:
            by_time[t_ms] = {"time_ms": t_ms, "beat_in_bar": bib, "meter": meter, "_db": False}
        else:
            if bib is not None and by_time[t_ms]["beat_in_bar"] is None:
                by_time[t_ms]["beat_in_bar"] = bib
            if meter is not None and by_time[t_ms]["meter"] is None:
                by_time[t_ms]["meter"] = meter

    beat_times = sorted(by_time.keys())
    for db_ms, db_meter in sorted(raw_downbeats, key=lambda x: x[0]):
        matched_t: Optional[int] = None
        best_dist = 26
        for bt in beat_times:
            dist = abs(bt - db_ms)
            if dist < best_dist:
                best_dist = dist
                matched_t = bt
        if matched_t is not None:
            by_time[matched_t]["beat_in_bar"] = 1
            by_time[matched_t]["_db"] = True
            if db_meter is not None:
                by_time[matched_t]["meter"] = db_meter
        else:
            by_time[db_ms] = {"time_ms": db_ms, "beat_in_bar": 1, "meter": db_meter, "_db": True}
            beat_times.append(db_ms)
            beat_times.sort()

    events_meters = _extract_events_meters(events_data)
    ordered = [by_time[t] for t in sorted(by_time.keys())]

    # Propagate bar-relative beat_in_bar strictly AFTER an identified downbeat (never fabricating pickup bar 1).
    current_bib: Optional[int] = None
    current_meter: Optional[List[int]] = None
    ev_idx = 0
    for item in ordered:
        t_ms = item["time_ms"]
        while ev_idx < len(events_meters) and events_meters[ev_idx][0] <= t_ms:
            current_meter = events_meters[ev_idx][1]
            ev_idx += 1
        if item["meter"] is not None:
            current_meter = item["meter"]
        else:
            item["meter"] = list(current_meter) if current_meter is not None else None

        if item["_db"] or item["beat_in_bar"] == 1:
            item["beat_in_bar"] = 1
            current_bib = 1
        elif item["beat_in_bar"] is not None:
            current_bib = int(item["beat_in_bar"])
        elif current_bib is not None:
            current_bib += 1
            item["beat_in_bar"] = current_bib

    beats_out: List[Dict[str, Any]] = []
    downbeats_ms: List[int] = []
    for item in ordered:
        bib_val = item["beat_in_bar"]
        if bib_val == 1:
            downbeats_ms.append(item["time_ms"])
        beats_out.append({
            "time_ms": item["time_ms"],
            "beat_in_bar": bib_val,
            "meter": item["meter"],
        })
    return beats_out, downbeats_ms


def parse_melody_full(melody_lab_path: Path, duration_ms: int) -> List[Dict[str, Any]]:
    """Parse melody_full.lab preserving simultaneous overlapping notes and vocal/instrumental tracks."""
    if not melody_lab_path.is_file():
        raise FileNotFoundError("melody_full.lab missing")
    notes: List[Dict[str, Any]] = []
    for line in melody_lab_path.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        parts = s.split()
        if len(parts) < 3:
            continue
        try:
            start_ms = max(0, int(round(float(parts[0]) * 1000.0)))
            end_ms = min(duration_ms, int(round(float(parts[1]) * 1000.0)))
            pitch = int(round(float(parts[2])))
        except ValueError:
            continue
        if not (0 <= start_ms < end_ms <= duration_ms) or not (0 <= pitch <= 127):
            continue
        track_raw = parts[3].strip().lower() if len(parts) >= 4 else ""
        if track_raw in ("0", "vocal", "vocals", "voice"):
            track = "vocal"
        elif track_raw in ("1", "instrumental", "ins", "instrument", "accompaniment"):
            track = "instrumental"
        else:
            track = "unknown"
        notes.append({
            "start_ms": start_ms,
            "end_ms": end_ms,
            "midi_pitch": pitch,
            "track": track,
        })
    notes.sort(key=lambda n: (n["start_ms"], n["end_ms"], n["midi_pitch"], n["track"]))
    return notes


def parse_labeled_segments(lab_path: Path, duration_ms: int) -> List[Dict[str, Any]]:
    """Parse chord.lab / key.lab / structure.lab into half-open [start_ms, end_ms) labeled segments."""
    if not lab_path.is_file():
        raise FileNotFoundError(f"{lab_path.name} missing")
    segs: List[Dict[str, Any]] = []
    for line in lab_path.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        parts = s.split(None, 2)
        if len(parts) < 3:
            continue
        try:
            start_ms = max(0, int(round(float(parts[0]) * 1000.0)))
            end_ms = min(duration_ms, int(round(float(parts[1]) * 1000.0)))
        except ValueError:
            continue
        label = parts[2].strip()
        if not label or not (0 <= start_ms < end_ms <= duration_ms):
            continue
        segs.append({"start_ms": start_ms, "end_ms": end_ms, "label": label})
    segs.sort(key=lambda x: (x["start_ms"], x["end_ms"]))
    return segs


def validate_abc_export(abc_path: Path, transcribe_result: Dict[str, Any]) -> str:
    if transcribe_result.get("abc_error"):
        raise ValueError(str(transcribe_result["abc_error"]))
    raw = ""
    if abc_path.is_file():
        raw = abc_path.read_text(encoding="utf-8").strip()
    elif isinstance(transcribe_result.get("abc"), str):
        raw = transcribe_result["abc"].strip()
    if not raw:
        raise ValueError("empty ABC output")
    has_x = any(ln.strip().startswith("X:") for ln in raw.splitlines())
    has_k = any(ln.strip().startswith("K:") for ln in raw.splitlines())
    has_m = any(ln.strip().startswith("M:") for ln in raw.splitlines())
    if not (has_x and has_k and has_m) or "|" not in raw:
        raise ValueError("malformed ABC score structure")
    return raw + "\n"


def validate_midi_export(midi_path: Path) -> bytes:
    if not midi_path.is_file():
        raise ValueError("transcription.mid missing")
    raw = midi_path.read_bytes()
    if len(raw) < 14 or raw[:4] != b"MThd":
        raise ValueError("invalid MIDI MThd header")
    return raw


def validate_events_export(events_path: Path) -> str:
    if not events_path.is_file():
        raise ValueError("events.json missing")
    raw = events_path.read_text(encoding="utf-8")
    json.loads(raw)
    return raw


def build_transcription_outputs(
    *,
    task_id: str,
    model_id: str,
    duration_ms: int,
    output_formats: List[str],
    scratch_dir: Path,
    transcribe_result: Dict[str, Any],
    out_dir: Path,
) -> Dict[str, Any]:
    """Parse & export every requested format with per-format fault isolation."""
    out_dir.mkdir(parents=True, exist_ok=True)
    format_status: Dict[str, str] = {}
    format_errors: Dict[str, Dict[str, str]] = {}

    events_parsed: Any = None
    events_path = scratch_dir / "events.json"
    if events_path.is_file():
        try:
            events_parsed = json.loads(events_path.read_text(encoding="utf-8"))
        except Exception:
            events_parsed = None

    analysis_doc: Dict[str, Any] = {
        "schema_version": "1.0",
        "task_id": task_id,
        "duration_ms": duration_ms,
        "model": model_id,
    }
    has_analysis_field = False

    def fail_fmt(fmt: str, code: str, exc: Exception) -> None:
        format_status[fmt] = "failed"
        msg = re.sub(r"/(?:models|tmp|opt|root)/\S+", "", str(exc)).strip()[:200] or code
        format_errors[fmt] = {"code": code, "message": msg}

    for fmt in output_formats:
        if fmt == "beats":
            try:
                beats, downbeats = parse_beats_and_downbeats(
                    scratch_dir / "beat.lab",
                    scratch_dir / "downbeat.lab",
                    duration_ms,
                    events_data=events_parsed,
                )
                analysis_doc["beats"] = beats
                analysis_doc["downbeats_ms"] = downbeats
                format_status["beats"] = "ready" if beats else "empty"
                has_analysis_field = True
            except Exception as exc:
                fail_fmt("beats", "analysis_export_failed", exc)
        elif fmt == "melody":
            try:
                mel = parse_melody_full(scratch_dir / "melody_full.lab", duration_ms)
                analysis_doc["melody"] = mel
                format_status["melody"] = "ready" if mel else "empty"
                has_analysis_field = True
            except Exception as exc:
                fail_fmt("melody", "analysis_export_failed", exc)
        elif fmt == "chords":
            try:
                chords = parse_labeled_segments(scratch_dir / "chord.lab", duration_ms)
                analysis_doc["chords"] = chords
                format_status["chords"] = "ready" if chords else "empty"
                has_analysis_field = True
            except Exception as exc:
                fail_fmt("chords", "analysis_export_failed", exc)
        elif fmt == "key":
            try:
                keys = parse_labeled_segments(scratch_dir / "key.lab", duration_ms)
                analysis_doc["key"] = keys
                format_status["key"] = "ready" if keys else "empty"
                has_analysis_field = True
            except Exception as exc:
                fail_fmt("key", "analysis_export_failed", exc)
        elif fmt == "structure":
            try:
                struct = parse_labeled_segments(scratch_dir / "structure.lab", duration_ms)
                analysis_doc["structure"] = struct
                format_status["structure"] = "ready" if struct else "empty"
                has_analysis_field = True
            except Exception as exc:
                fail_fmt("structure", "analysis_export_failed", exc)

    outputs: List[Dict[str, str]] = []
    if has_analysis_field:
        (out_dir / "analysis.json").write_text(
            json.dumps(analysis_doc, ensure_ascii=False) + "\n", encoding="utf-8"
        )
        outputs.append({"type": "analysis", "content_type": "application/json"})

    if "abc" in output_formats:
        try:
            abc_txt = validate_abc_export(scratch_dir / "score.abc", transcribe_result)
            (out_dir / "score.abc").write_text(abc_txt, encoding="utf-8")
            format_status["abc"] = "ready"
            outputs.append({"type": "abc", "content_type": "text/plain; charset=utf-8"})
        except Exception as exc:
            fail_fmt("abc", "abc_export_failed", exc)

    if "midi" in output_formats:
        try:
            mid_bytes = validate_midi_export(scratch_dir / "transcription.mid")
            (out_dir / "transcription.mid").write_bytes(mid_bytes)
            format_status["midi"] = "ready"
            outputs.append({"type": "midi", "content_type": "audio/midi"})
        except Exception as exc:
            fail_fmt("midi", "midi_export_failed", exc)

    if "events" in output_formats:
        try:
            ev_raw = validate_events_export(events_path)
            (out_dir / "events.json").write_text(ev_raw, encoding="utf-8")
            format_status["events"] = "ready"
            outputs.append({"type": "events", "content_type": "application/json"})
        except Exception as exc:
            fail_fmt("events", "events_export_failed", exc)

    if not outputs:
        first_err = next(iter(format_errors.values()), {"code": "transcription_failed", "message": "all requested formats failed"})
        raise RuntimeError(f"{first_err['code']}: {first_err['message']}")

    partial = any(st == "failed" for st in format_status.values())
    meta: Dict[str, Any] = {
        "duration_ms": duration_ms,
        "model_revision": MODEL_REVISION,
        "format_status": format_status,
        "partial": partial,
    }
    if format_errors:
        meta["format_errors"] = format_errors
    return {"metadata": meta, "outputs": outputs}
