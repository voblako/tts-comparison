from contextlib import contextmanager
import io
import tempfile
import time
from typing import Any, Generator

import modal

app = modal.App("example-tts-jobs")

MAX_CONTAINERS_PER_MODEL = 1
MAX_INPUTS_PER_CONTAINER = 1
MODEL_CACHE_PATH = "/root/.cache/huggingface"

audio8_cache_volume = modal.Volume.from_name("tts-audio8-model-cache", create_if_missing=True)
zonos_cache_volume = modal.Volume.from_name("tts-zonos3-model-cache", create_if_missing=True)
voxcpm_cache_volume = modal.Volume.from_name("tts-voxcpm-model-cache", create_if_missing=True)
omnivoice_cache_volume = modal.Volume.from_name("tts-omnivoice-model-cache", create_if_missing=True)
voxtream_cache_volume = modal.Volume.from_name("tts-voxtream-model-cache", create_if_missing=True)

tts_image = (
    modal.Image.debian_slim(python_version="3.12")
    .uv_pip_install(
        "torch",
        "torchaudio",
        "transformers",
        "soundfile",
        "safetensors",
        "accelerate",
        "numpy",
        "librosa",
        "pydub",
        "webdataset",
        "tensorboardx",
        "ipython",
        "zyphra-textnorm",
        "voxcpm",
        "omnivoice",
    )
    .env({"HF_HOME": MODEL_CACHE_PATH})
)

voxtream_image = (
    modal.Image.debian_slim(python_version="3.12")
    .apt_install("espeak-ng")
    .uv_pip_install(
        "torch",
        "torchaudio",
        "numpy",
        "soundfile",
        "voxtream==0.3.0",
    )
    .env({"HF_HOME": MODEL_CACHE_PATH})
)

_MODEL_CACHE: dict[str, Any] = {}


def _wav_bytes(waveform: Any, sample_rate: int) -> bytes:
    import soundfile as sf

    buffer = io.BytesIO()
    sf.write(buffer, waveform, sample_rate, format="WAV")
    return buffer.getvalue()


def _start_inference(torch: Any) -> float:
    if torch.cuda.is_available():
        torch.cuda.synchronize()
        torch.cuda.reset_peak_memory_stats()
    return time.perf_counter()


def _generation_metrics(
    torch: Any,
    started_at: float,
    waveform: Any,
    sample_rate: int,
) -> dict[str, Any]:
    gpu_model = None
    peak_memory_allocated_bytes = None
    peak_memory_reserved_bytes = None
    if torch.cuda.is_available():
        torch.cuda.synchronize()
        gpu_model = torch.cuda.get_device_name(torch.cuda.current_device())
        peak_memory_allocated_bytes = torch.cuda.max_memory_allocated()
        peak_memory_reserved_bytes = torch.cuda.max_memory_reserved()

    return {
        "inference_seconds": time.perf_counter() - started_at,
        "audio_duration_seconds": waveform.shape[0] / sample_rate,
        "gpu_model": gpu_model,
        "gpu_peak_memory_allocated_bytes": peak_memory_allocated_bytes,
        "gpu_peak_memory_reserved_bytes": peak_memory_reserved_bytes,
    }


@contextmanager
def _reference_audio_file(audio: bytes) -> Generator[str, None, None]:
    with tempfile.NamedTemporaryFile(suffix=".wav") as audio_file:
        audio_file.write(audio)
        audio_file.flush()
        yield audio_file.name


@app.function(
    image=tts_image,
    gpu=["T4", "L4","A10"],
    max_containers=MAX_CONTAINERS_PER_MODEL,
    scaledown_window=10, #Через 10 секунд бездействия контейнер будет убит, чтобы не тратить ресурсы
    retries=1,
    timeout=900,
    volumes={MODEL_CACHE_PATH: audio8_cache_volume},
)
@modal.concurrent(max_inputs=MAX_INPUTS_PER_CONTAINER)
def generate_audio8(
    text: str, reference_text: str, reference_audio: bytes
) -> dict[str, Any]:
    import torch
    from transformers import AutoModel, AutoProcessor

    if "audio8" not in _MODEL_CACHE:
        model_id = "Edge0/Audio8-TTS-Realistic-Air"
        processor = AutoProcessor.from_pretrained(model_id, trust_remote_code=True)
        device = "cuda" if torch.cuda.is_available() else "cpu"
        dtype = torch.bfloat16 if device == "cuda" else torch.float32
        model = AutoModel.from_pretrained(
            model_id,
            trust_remote_code=True,
            dtype=dtype,
        ).eval().to(device)
        audio8_cache_volume.commit()
        _MODEL_CACHE["audio8"] = (processor, model, device)

    processor, model, device = _MODEL_CACHE["audio8"]
    with _reference_audio_file(reference_audio) as audio_path:
        inputs = processor(
            text=[text],
            reference_audio=[audio_path],
            reference_text=[reference_text],
            return_tensors="pt",
        )
    inputs = {name: value.to(device) for name, value in inputs.items()}

    started_at = _start_inference(torch)
    with torch.inference_mode():
        output = model.generate(
            **inputs,
            max_new_tokens=1024,
            temperature=0.8,
            top_p=0.95,
            top_k=50,
            do_sample=True,
            return_dict_in_generate=True,
        )
        waveforms, waveform_lengths = model.decode_audio(output.codes)

    waveform = waveforms[0, : int(waveform_lengths[0])].float().cpu().numpy()
    sample_rate = model.config.codec_sample_rate
    metrics = _generation_metrics(torch, started_at, waveform, sample_rate)
    return {"audio": _wav_bytes(waveform, sample_rate), "metrics": metrics}


@app.function(
    image=tts_image,
    gpu=["T4", "L4","A10"],
    max_containers=MAX_CONTAINERS_PER_MODEL,
    scaledown_window=10, #Через 10 секунд бездействия контейнер будет убит, чтобы не тратить ресурсы
    retries=1,
    timeout=900,
    volumes={MODEL_CACHE_PATH: zonos_cache_volume},
)
@modal.concurrent(max_inputs=MAX_INPUTS_PER_CONTAINER)
def generate_zonos3(text: str, reference_audio: bytes) -> dict[str, Any]:
    import soundfile as sf
    import torch
    from transformers import AutoModel

    if "zonos3" not in _MODEL_CACHE:
        model = AutoModel.from_pretrained("Zyphra/ZONOS3-Mini-hf", trust_remote_code=True)
        device = "cuda" if torch.cuda.is_available() else "cpu"
        _MODEL_CACHE["zonos3"] = model.to(device)
        zonos_cache_volume.commit()

    model = _MODEL_CACHE["zonos3"]
    waveform, sample_rate = sf.read(
        io.BytesIO(reference_audio),
        dtype="float32",
        always_2d=True,
    )
    started_at = _start_inference(torch)
    output = model.generate(
        text,
        speaker_audio=waveform.T,
        speaker_sample_rate=sample_rate,
        seed=1,
    )
    waveform = output.waveform.detach().cpu().numpy()
    metrics = _generation_metrics(torch, started_at, waveform, output.sampling_rate)
    return {
        "audio": _wav_bytes(waveform, output.sampling_rate),
        "metrics": metrics,
    }


@app.function(
    image=tts_image,
    gpu=["T4", "L4","A10"],
    max_containers=MAX_CONTAINERS_PER_MODEL,
    scaledown_window=10, #Через 10 секунд бездействия контейнер будет убит, чтобы не тратить ресурсы
    retries=1,
    timeout=900,
    volumes={MODEL_CACHE_PATH: voxcpm_cache_volume},
)
@modal.concurrent(max_inputs=MAX_INPUTS_PER_CONTAINER)
def generate_voxcpm(text: str, reference_audio: bytes) -> dict[str, Any]:
    import torch
    from voxcpm import VoxCPM

    if "voxcpm" not in _MODEL_CACHE:
        _MODEL_CACHE["voxcpm"] = VoxCPM.from_pretrained(
            "openbmb/VoxCPM2",
            load_denoiser=False,
        )
        voxcpm_cache_volume.commit()

    model = _MODEL_CACHE["voxcpm"]
    with _reference_audio_file(reference_audio) as audio_path:
        started_at = _start_inference(torch)
        waveform = model.generate(
            text=text,
            reference_wav_path=audio_path,
            cfg_value=2.0,
            inference_timesteps=10,
        )
    if hasattr(waveform, "detach"):
        waveform = waveform.detach().cpu().numpy()
    sample_rate = model.tts_model.sample_rate
    metrics = _generation_metrics(torch, started_at, waveform, sample_rate)
    return {"audio": _wav_bytes(waveform, sample_rate), "metrics": metrics}


@app.function(
    image=tts_image,
    gpu=["T4", "L4","A10"],
    max_containers=MAX_CONTAINERS_PER_MODEL,
    scaledown_window=10, #Через 10 секунд бездействия контейнер будет убит, чтобы не тратить ресурсы
    retries=1,
    timeout=900,
    volumes={MODEL_CACHE_PATH: omnivoice_cache_volume},
)
@modal.concurrent(max_inputs=MAX_INPUTS_PER_CONTAINER)
def generate_omnivoice(
    text: str, reference_text: str, reference_audio: bytes
) -> dict[str, Any]:
    import torch
    from omnivoice import OmniVoice

    if "omnivoice" not in _MODEL_CACHE:
        has_cuda = torch.cuda.is_available()
        _MODEL_CACHE["omnivoice"] = OmniVoice.from_pretrained(
            "k2-fsa/OmniVoice",
            device_map="cuda:0" if has_cuda else "cpu",
            dtype=torch.float16 if has_cuda else torch.float32,
        )
        omnivoice_cache_volume.commit()

    model = _MODEL_CACHE["omnivoice"]
    with _reference_audio_file(reference_audio) as audio_path:
        started_at = _start_inference(torch)
        waveforms = model.generate(
            text=text,
            ref_audio=audio_path,
            ref_text=reference_text,
        )
    waveform = waveforms[0]
    if hasattr(waveform, "detach"):
        waveform = waveform.detach().cpu().numpy()
    sample_rate = 24000
    metrics = _generation_metrics(torch, started_at, waveform, sample_rate)
    return {"audio": _wav_bytes(waveform, sample_rate), "metrics": metrics}


@app.function(
    image=voxtream_image,
    gpu=["T4", "L4", "A10"],
    max_containers=MAX_CONTAINERS_PER_MODEL,
    scaledown_window=10,
    retries=1,
    timeout=900,
    volumes={MODEL_CACHE_PATH: voxtream_cache_volume},
)
@modal.concurrent(max_inputs=MAX_INPUTS_PER_CONTAINER)
def generate_voxtream(text: str, reference_audio: bytes) -> dict[str, Any]:
    import json
    from pathlib import Path

    import numpy as np
    import torch
    from voxtream.config import SpeechGeneratorConfig
    from voxtream.generator import SpeechGenerator
    from voxtream.resources import find_file
    from voxtream.utils.text.language_detection import LanguageDetector
    from voxtream.utils.generator import set_seed

    if "voxtream" not in _MODEL_CACHE:
        set_seed()
        with open(find_file("configs/generator.json")) as config_file:
            config = SpeechGeneratorConfig(**json.load(config_file))
        with open(find_file("configs/speaking_rate.json")) as rate_file:
            speaking_rate_config = json.load(rate_file)
        generator = SpeechGenerator(config, speaking_rate_config)
        detector = LanguageDetector(generator.languages)
        _MODEL_CACHE["voxtream"] = (generator, detector)
        voxtream_cache_volume.commit()

    generator, detector = _MODEL_CACHE["voxtream"]
    detection = detector.detect(text, prior="ru")
    language = detection.language
    text = detection.spans if detection.spans else text

    with _reference_audio_file(reference_audio) as audio_path:
        started_at = _start_inference(torch)
        audio_frames = [
            frame
            for frame, _ in generator.generate_stream(
                prompt_audio_path=Path(audio_path),
                text=text,
                language=language,
            )
        ]

    if not audio_frames:
        raise RuntimeError("VoXtream3 generated no audio frames")
    waveform = np.concatenate(audio_frames).astype(np.float32)
    sample_rate = generator.config.mimi_sr
    metrics = _generation_metrics(torch, started_at, waveform, sample_rate)
    return {"audio": _wav_bytes(waveform, sample_rate), "metrics": metrics}


@app.local_entrypoint()
def main():
    print("Deploy this app, then submit generation jobs through tts_webapp.py.")
