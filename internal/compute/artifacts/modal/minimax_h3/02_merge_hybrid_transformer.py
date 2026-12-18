def merge_hybrid_transformer(
    fl_dir: Path,
    ref_dir: Path,
    out_dir: Path,
    start_block: int = 25,
    end_block: int = 49,
    force_copy: bool = False,
    safetensors_io: Optional[Callable[[], Tuple[Any, Any]]] = None,
) -> Dict[str, Any]:
    t0 = time.time()
    fl_index_path = fl_dir / "model.safetensors.index.json"
    ref_index_path = ref_dir / "model.safetensors.index.json"
    fl_config_path = fl_dir / "config.json"

    for required in (fl_index_path, ref_index_path, fl_config_path):
        if not required.is_file():
            raise FileNotFoundError(f"Required file not found: {required}")

    fl_idx = json.loads(fl_index_path.read_text(encoding="utf-8"))
    ref_idx = json.loads(ref_index_path.read_text(encoding="utf-8"))

    swap_keys = build_swap_keys(start_block, end_block)
    for k in sorted(swap_keys):
        if k not in fl_idx["weight_map"]:
            raise KeyError(f"Missing key in FL2VA index: {k}")
        if k not in ref_idx["weight_map"]:
            raise KeyError(f"Missing key in Ref2VA index: {k}")

    affected_shards = sorted({fl_idx["weight_map"][k] for k in swap_keys})
    all_shards = sorted(set(fl_idx["weight_map"].values()))

    if out_dir.resolve() in (fl_dir.resolve(), ref_dir.resolve()):
        raise ValueError("Output directory must not overwrite FL2VA or Ref2VA source checkpoints")
    if out_dir.exists():
        shutil.rmtree(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    shutil.copy2(fl_config_path, out_dir / "config.json")
    shutil.copy2(fl_index_path, out_dir / "model.safetensors.index.json")

    if safetensors_io is not None:
        safe_open, save_file = safetensors_io()
    else:
        from safetensors import safe_open as _so
        from safetensors.torch import save_file as _sf

        safe_open, save_file = _so, _sf

    ref_handles: Dict[str, Any] = {}

    def get_ref_tensor(k: str):
        sf = ref_idx["weight_map"][k]
        if sf not in ref_handles:
            ref_handles[sf] = safe_open(str(ref_dir / sf), framework="pt", device="cpu")
        return ref_handles[sf].get_tensor(k)

    replaced = 0
    hardlinked: List[str] = []
    copied: List[str] = []
    rewritten: List[str] = []

    try:
        for sf in all_shards:
            src = fl_dir / sf
            dst = out_dir / sf
            if sf not in affected_shards:
                if not force_copy:
                    try:
                        os.link(src, dst)
                        hardlinked.append(sf)
                        print(f"  [hardlink] {sf}", flush=True)
                        continue
                    except OSError:
                        pass
                shutil.copy2(src, dst)
                copied.append(sf)
                print(f"  [copy]     {sf}", flush=True)
            else:
                tensors = {}
                with safe_open(str(src), framework="pt", device="cpu") as f:
                    meta = f.metadata()
                    for k in f.keys():
                        if k in swap_keys:
                            tensors[k] = get_ref_tensor(k)
                            replaced += 1
                        else:
                            tensors[k] = f.get_tensor(k)
                save_file(tensors, str(dst), metadata=meta)
                rewritten.append(sf)
                print(f"  [rewritten] {sf} ({len(tensors)} tensors)", flush=True)
    finally:
        for h in ref_handles.values():
            close_fn = getattr(h, "close", None)
            if callable(close_fn):
                close_fn()

    if replaced != len(swap_keys):
        raise RuntimeError(f"Expected {len(swap_keys)} replaced tensors, got {replaced}")

    elapsed = round(time.time() - t0, 2)
    manifest = {
        "replaced": replaced,
        "expected": len(swap_keys),
        "start_block": start_block,
        "end_block": end_block,
        "hardlinked": hardlinked,
        "copied": copied,
        "rewritten": rewritten,
        "elapsed_s": elapsed,
    }
    (out_dir / ".hybrid_b25_49_ready.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    print(f"[hybrid-merge] replaced={replaced}/{len(swap_keys)} tensors in {elapsed}s -> {out_dir}", flush=True)
    return manifest


def _is_hybrid_ready(hybrid_dir: Path) -> bool:
    marker = hybrid_dir / ".hybrid_b25_49_ready.json"
    index_path = hybrid_dir / "model.safetensors.index.json"
    if not marker.is_file() or not index_path.is_file() or not (hybrid_dir / "config.json").is_file():
        return False
    try:
        meta = json.loads(marker.read_text(encoding="utf-8"))
        if meta.get("replaced") != 50:
            return False
        idx = json.loads(index_path.read_text(encoding="utf-8"))
        shards = sorted(set(idx.get("weight_map", {}).values()))
        return bool(shards) and all((hybrid_dir / sf).is_file() and (hybrid_dir / sf).stat().st_size > 0 for sf in shards)
    except Exception:
        return False


def _hardlink_tree_if_missing(src_root: Path, dst_root: Path) -> int:
    linked = 0
    if not src_root.is_dir():
        return linked
    for src_file in src_root.rglob("*"):
        if not src_file.is_file():
            continue
        rel = src_file.relative_to(src_root)
        dst_file = dst_root / rel
        if dst_file.is_file() and dst_file.stat().st_size == src_file.stat().st_size:
            continue
        dst_file.parent.mkdir(parents=True, exist_ok=True)
        dst_file.unlink(missing_ok=True)
        try:
            os.link(src_file, dst_file)
        except OSError:
            shutil.copy2(src_file, dst_file)
        linked += 1
    return linked


def build_base_snapshot_filters(text_encoder_mode: Optional[str] = None) -> Tuple[List[str], List[str]]:
    """Build HF snapshot_download (allow_patterns, ignore_patterns) for MiniMax-H3 base weights.

    In `nvfp4_awq` mode SGLang overrides the text encoder weights via
    `--component-weights-paths.text_encoder`, so we only pull the ~11.6 MB config/tokenizer
    metadata under `Ref2VA/text_encoder/` and skip all 62.14 GiB of bf16 `.safetensors` shards.
    """
    eff_mode = (TEXT_ENCODER_MODE if text_encoder_mode is None else str(text_encoder_mode)).strip().lower() or "nvfp4_awq"
    allow_patterns = [
        "model_index.json",
        "FL2VA/model_index.json",
        "FL2VA/transformer/*",
        "Ref2VA/model_index.json",
        "Ref2VA/processor/*",
        "Ref2VA/tokenizer/*",
        "Ref2VA/video_vae/*",
        "Ref2VA/audio_vae/*",
        "Ref2VA/transformer/config.json",
        "Ref2VA/transformer/model.safetensors.index.json",
        "Ref2VA/transformer/model-00007-of-00013.safetensors",
        "Ref2VA/transformer/model-00008-of-00013.safetensors",
        "Ref2VA/transformer/model-00009-of-00013.safetensors",
        "Ref2VA/transformer/model-00010-of-00013.safetensors",
        "Ref2VA/transformer/model-00011-of-00013.safetensors",
        "Ref2VA/transformer/model-00012-of-00013.safetensors",
        "Ref2VA/transformer/model-00013-of-00013.safetensors",
    ]
    ignore_patterns: List[str] = []
    if eff_mode == "bf16":
        allow_patterns.append("Ref2VA/text_encoder/*")
    elif eff_mode == "nvfp4_awq":
        allow_patterns.extend(
            [
                "Ref2VA/text_encoder/*.json",
                "Ref2VA/text_encoder/*.txt",
            ]
        )
        ignore_patterns.extend(
            [
                "Ref2VA/text_encoder/*.safetensors",
                "Ref2VA/text_encoder/model.safetensors.index.json",
            ]
        )
    else:
        raise ValueError(f"Unsupported text_encoder_mode: {eff_mode}")
    return allow_patterns, ignore_patterns


def _ensure_weights_and_hybrid_ready() -> Dict[str, Any]:
    from huggingface_hub import hf_hub_download, snapshot_download

    t0 = time.time()
    base_dir = Path(BASE_MODEL_DIR)
    hybrid_dir = Path(HYBRID_MODEL_DIR)
    lora_dir = Path(LORA_DIR)
    for d in (base_dir, lora_dir, Path(INPUTS_DIR), Path(OUTPUTS_DIR)):
        d.mkdir(parents=True, exist_ok=True)

    hf_tok = os.environ.get("HF_TOKEN") or None
    ephemeral_cache = "/tmp/hf-dl-cache"
    os.makedirs(ephemeral_cache, exist_ok=True)

    # SGLang v0.5.23 MiniMaxH3Pipeline maps --model-variant hybrid to subfolder "Ref2VA"
    # and overrides transformer weights from --component-weights-paths.transformer.
    # On HuggingFace MiniMaxAI/MiniMax-H3, text_encoder / video_vae / audio_vae / processor / tokenizer
    # have 100% identical Git-LFS SHA-256 hashes between FL2VA and Ref2VA, while merge_hybrid_transformer
    # (blocks 25..49 adaln_proj) reads all 13 FL2VA/transformer shards and shards 00007..00013 of Ref2VA/transformer.
    allow_patterns, ignore_patterns = build_base_snapshot_filters(TEXT_ENCODER_MODE)
    print(
        f"[download_weights] Syncing {HF_MODEL_REPO} (te={TEXT_ENCODER_MODE}) into {BASE_MODEL_DIR} ...",
        flush=True,
    )
    snapshot_download(
        repo_id=HF_MODEL_REPO,
        local_dir=BASE_MODEL_DIR,
        cache_dir=ephemeral_cache,
        token=hf_tok,
        allow_patterns=allow_patterns,
        ignore_patterns=ignore_patterns or None,
    )

    # Hardlink identical non-transformer components from Ref2VA into FL2VA at zero Volume cost
    for shared_sub in ("processor", "tokenizer", "text_encoder", "video_vae", "audio_vae"):
        _hardlink_tree_if_missing(base_dir / "Ref2VA" / shared_sub, base_dir / "FL2VA" / shared_sub)

    if TEXT_ENCODER_MODE == "nvfp4_awq":
        te_dir = Path(NVFP4_TE_DIR)
        te_dir.mkdir(parents=True, exist_ok=True)
        te_file = te_dir / NVFP4_TE_FILENAME
        if not te_file.is_file() or te_file.stat().st_size < 10_000_000_000:
            print(f"[download_weights] Downloading 4-bit TE {NVFP4_TE_REPO}/{NVFP4_TE_SUBPATH} ...", flush=True)
            dl_te = Path(
                hf_hub_download(
                    repo_id=NVFP4_TE_REPO,
                    filename=NVFP4_TE_SUBPATH,
                    local_dir=str(te_dir),
                    cache_dir=ephemeral_cache,
                    token=hf_tok,
                )
            )
            if dl_te.resolve() != te_file.resolve():
                os.replace(dl_te, te_file)

    tier_lora = _TIER_CFG.get("lora_cfg")
    lora_file: Optional[Path] = None
    if tier_lora:
        t_lora_dir = Path(tier_lora["dir"])
        t_lora_dir.mkdir(parents=True, exist_ok=True)
        lora_file = t_lora_dir / tier_lora["weight_name"]
        if not lora_file.is_file() or lora_file.stat().st_size < 100_000_000:
            print(f"[download_weights] Downloading LoRA {tier_lora['repo']}/{tier_lora['weight_name']} ...", flush=True)
            hf_hub_download(
                repo_id=tier_lora["repo"],
                filename=tier_lora["weight_name"],
                local_dir=str(t_lora_dir),
                cache_dir=ephemeral_cache,
                token=hf_tok,
            )

    # Durably commit downloaded base weights + LoRA before running Hybrid b25-49 merge
    weights_vol.commit()

    if _is_hybrid_ready(hybrid_dir):
        merge_info = json.loads((hybrid_dir / ".hybrid_b25_49_ready.json").read_text(encoding="utf-8"))
        merge_info["cached"] = True
        print(f"[download_weights] Hybrid b25-49 already verified at {HYBRID_MODEL_DIR}", flush=True)
    else:
        merge_info = merge_hybrid_transformer(
            fl_dir=base_dir / "FL2VA" / "transformer",
            ref_dir=base_dir / "Ref2VA" / "transformer",
            out_dir=hybrid_dir,
            start_block=25,
            end_block=49,
        )
        merge_info["cached"] = False

    # Clean HuggingFace local_dir download staging metadata if present so Volume stays lean
    shutil.rmtree(base_dir / ".cache", ignore_errors=True)
    shutil.rmtree(lora_dir / ".cache", ignore_errors=True)
    shutil.rmtree(ephemeral_cache, ignore_errors=True)

    weights_vol.commit()
    return {
        "ok": True,
        "base_model_dir": BASE_MODEL_DIR,
        "hybrid_model_dir": HYBRID_MODEL_DIR,
        "text_encoder_mode": TEXT_ENCODER_MODE,
        "lora_file": str(lora_file) if lora_file else None,
        "lora_bytes": lora_file.stat().st_size if (lora_file and lora_file.is_file()) else 0,
        "hybrid_merge": merge_info,
        "elapsed_s": round(time.time() - t0, 2),
    }


@app.function(
    image=dl_image,
    cpu=16,
    memory=65536,
    ephemeral_disk=524288,
    volumes={"/models": weights_vol},
    secrets=[auth_secret],
    timeout=3600,
)
def download_weights() -> Dict[str, Any]:
    return _ensure_weights_and_hybrid_ready()


# ---------------------------------------------------------------------------
# MiniMax-H3 Prompt Tag Normalizer, Audio Hygiene & Structured Context-IR
# ---------------------------------------------------------------------------

_IMG_TAG_RE = re.compile(
    r"(?<![A-Za-z0-9_])[@\uff20](?:\u56fe\u7247|\u56fe|images?|pictures?|imgs?)\s*([1-9]\d*)(?!\d)",
    re.IGNORECASE,
)
_VID_TAG_RE = re.compile(
    r"(?<![A-Za-z0-9_])[@\uff20](?:\u89c6\u9891|videos?|vids?)\s*([1-9]\d*)(?!\d)",
    re.IGNORECASE,
)
_AUD_TAG_RE = re.compile(
    r"(?<![A-Za-z0-9_])[@\uff20](?:\u97f3\u9891|\u58f0\u97f3|\u914d\u97f3|audios?|voices?)\s*([1-9]\d*)(?!\d)",
    re.IGNORECASE,
)

_STRUCTURED_MARKERS = (
    "overall_soundscape:",
    "integrated_multimodal_description:",
    "subject_definitions:",
    "non_diegetic_music:",
)

_CODE_FENCE_RE = re.compile(r"^\s*\x60\x60\x60[a-zA-Z0-9_-]*\s*\n(.*?)\n\s*\x60\x60\x60\s*$", re.DOTALL)
_NA_MUSIC_SECTION_RE = re.compile(
    r"(?im)^(non_diegetic_music:\s*(?:\r?\n|\s+))(?:n/?a|none)\b[^\n]*(?:\r?\n[^\n]*)*$"
)
_SHOT_NUM_RE = re.compile(r"\[Shot\s+(\d+)\]")
_PART_ONE_ALIGN_RE = re.compile(
    r"(?im)^(?:For the target video,\s*at\s+0\.00\s+seconds[^\n]*|How the reference pictures align with the target video[^\n]*)\r?\n*"
)
_SPEECH_HINT_RE = re.compile(
    r"(?:<d>|\(S[1-9]\)|\b(?:says?|speaks?|speaking|talking|dialogue|voiceover|narrat(?:es?|ing|ion)|sing(?:s|ing)?)\b"
    r"|\u8bf4|\u8bb2|\u5f00\u53e3|\u53f0\u8bcd|\u5bf9\u767d|\u65c1\u767d|\u914d\u97f3|\u5531)",
    re.IGNORECASE,
)
_MUSIC_HINT_RE = re.compile(
    r"(?:\b(?:bgm|background\s+music|soundtrack|orchestral\s+score|musical\s+score)\b"
    r"|\u80cc\u666f\u97f3\u4e50|\u914d\u4e50|\u4ea4\u54cd\u4e50)",
    re.IGNORECASE,
)


@dataclass(frozen=True)
class ReferenceContext:
    task: str
    duration_s: int = 5
    num_ref_images: int = 0
    num_ref_videos: int = 0
    num_ref_audios: int = 0
    has_first_frame: bool = False
    has_last_frame: bool = False
    silent_ref_video_indices: Tuple[int, ...] = ()

    @property
    def has_any_reference(self) -> bool:
        return (self.num_ref_images + self.num_ref_videos + self.num_ref_audios) > 0

    @property
    def submode(self) -> str:
        if self.task == "ref2va" and self.has_any_reference:
            return "Ref2VA"
        if self.has_first_frame and self.has_last_frame:
            return "FL2VA"
        if self.has_first_frame:
            return "I2VA"
        if self.has_last_frame:
            return "L2VA"
        return "T2VA"


def build_reference_context(
    task: str,
    duration_s: int,
    conditions: List[Dict[str, Any]],
    silent_ref_video_indices: Tuple[int, ...] = (),
) -> ReferenceContext:
    n_img = 0
    n_vid = 0
    n_aud = 0
    has_first = False
    has_last = False
    for cond in conditions:
        ctype = str(cond.get("type") or "").lower()
        role = str(cond.get("role") or "reference").lower()
        fidx = cond.get("frame_index")
        if ctype == "image" and role == "keyframe":
            if fidx == 0:
                has_first = True
            elif fidx == -1:
                has_last = True
        elif ctype == "image":
            n_img += 1
        elif ctype == "video":
            n_vid += 1
        elif ctype == "audio":
            n_aud += 1
    clean_silent = tuple(sorted({int(i) for i in silent_ref_video_indices if 1 <= int(i) <= n_vid}))
    return ReferenceContext(
        task=task,
        duration_s=max(1, int(duration_s)),
        num_ref_images=n_img,
        num_ref_videos=n_vid,
        num_ref_audios=n_aud,
        has_first_frame=has_first,
        has_last_frame=has_last,
        silent_ref_video_indices=clean_silent,
    )


def normalize_expansion_mode(raw_mode: Any, default_mode: str = "balanced") -> str:
    mode = str(raw_mode or "").strip().lower()
    if not mode:
        mode = str(default_mode or "balanced").strip().lower()
    if mode in ("disabled", "disable", "off", "none", "false", "0"):
        return "disabled"
    if mode in ("fast", "balanced", "quality"):
        return mode
    return "balanced"


def normalize_reference_tags(prompt: str, ctx: ReferenceContext) -> str:
    text = str(prompt or "").strip()
    if not text:
        return text

    submode = ctx.submode

    def replace_img(match: re.Match) -> str:
        idx = int(match.group(1))
        if ctx.num_ref_images > 0:
            if 1 <= idx <= ctx.num_ref_images:
                return f"<Picture {idx}>"
            return match.group(0)
        if submode in ("I2VA", "L2VA") and idx == 1:
            return "<Picture 1>"
        if submode == "FL2VA":
            if idx == 1:
                return "Picture 1"
            if idx == 2:
                return "Picture 2"
        return match.group(0)

    def replace_vid(match: re.Match) -> str:
        idx = int(match.group(1))
        if ctx.num_ref_videos > 0 and 1 <= idx <= ctx.num_ref_videos:
            return f"<Video {idx}>"
        return match.group(0)

    def replace_aud(match: re.Match) -> str:
        idx = int(match.group(1))
        if ctx.num_ref_audios > 0 and 1 <= idx <= ctx.num_ref_audios:
            return f"<Audio {idx}>"
        return match.group(0)

    text = _IMG_TAG_RE.sub(replace_img, text)
    text = _VID_TAG_RE.sub(replace_vid, text)
    text = _AUD_TAG_RE.sub(replace_aud, text)
    text = re.sub(r"[ \t]{2,}", " ", text)
    return text.strip()


def is_already_structured_h3_prompt(prompt: str) -> bool:
    lower = str(prompt or "").lower()
    return sum(1 for marker in _STRUCTURED_MARKERS if marker in lower) >= 2


def build_keyframe_alignment_line(submode: str, duration_s: int, final_shot_num: int = 1) -> str:
    dur = f"{max(1, int(duration_s)):.2f}"
    n = max(1, int(final_shot_num))
    if submode == "I2VA":
        return "For the target video, at 0.00 seconds into the target video, <Picture 1> (from [Shot 1]) is fully referenced."
    if submode == "FL2VA":
        return (
            f"How the reference pictures align with the target video — "
            f"Picture 1 (from Shot 1) aligns with the 0.00-second mark of the target video; "
            f"Picture 2 (from Shot {n}) aligns with the {dur}-second mark of the target video."
        )
    if submode == "L2VA":
        return (
            f"How the reference pictures align with the target video — "
            f"<Picture 1> (from [Shot {n}]) aligns with the {dur}-second mark of the target video."
        )
    return ""


def _highest_shot_number(text: str) -> int:
    nums = [int(m.group(1)) for m in _SHOT_NUM_RE.finditer(text)]
    return max(nums) if nums else 1


def postprocess_output(text: str, ctx: ReferenceContext) -> str:
    cleaned = text.strip()
    m = _CODE_FENCE_RE.match(cleaned)
    if m:
        cleaned = m.group(1).strip()
    cleaned = _NA_MUSIC_SECTION_RE.sub(r"\1N/A", cleaned)
    cleaned = normalize_reference_tags(cleaned, ctx)

    submode = ctx.submode
    if submode in ("I2VA", "FL2VA", "L2VA"):
        body = _PART_ONE_ALIGN_RE.sub("", cleaned).lstrip()
        final_shot = _highest_shot_number(body)
        header = build_keyframe_alignment_line(submode, ctx.duration_s, final_shot)
        cleaned = f"{header}\n\n{body}"

    return cleaned.strip()
