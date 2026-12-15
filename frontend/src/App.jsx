import { useCallback, useEffect, useRef, useState } from 'react';
import './App.css';

const API_URL = (import.meta.env.VITE_BACKEND_API_URL ?? '').replace(/\/+$/, '');
const POLL_INTERVAL_MS = 1500;
const MAX_POLL_TIME_MS = 40 * 60 * 1000;

const MODELS = [
  { id: 'audio8', name: 'Audio-8', color: 'red' },
  { id: 'zonos3-mini', name: 'ZONOS3 Mini', color: 'green' },
  { id: 'voxcpm2', name: 'VoxCPM2', color: 'blue' },
  { id: 'omnivoice', name: 'OmniVoice', color: 'yellow' },
  { id: 'voxtream3', name: 'VoXtream3', color: 'purple' },
];

const INITIAL_RESULTS = MODELS.map((model) => ({
  ...model,
  status: 'idle',
  audioUrl: null,
  metrics: null,
  error: null,
  rank: '',
}));

const wait = (milliseconds, signal) =>
  new Promise((resolve, reject) => {
    let timeout;
    const onAbort = () => {
      window.clearTimeout(timeout);
      signal.removeEventListener('abort', onAbort);
      reject(new DOMException('Запрос отменён.', 'AbortError'));
    };
    if (signal.aborted) {
      onAbort();
      return;
    }
    timeout = window.setTimeout(() => {
      signal.removeEventListener('abort', onAbort);
      resolve();
    }, milliseconds);
    signal.addEventListener('abort', onAbort, { once: true });
  });

async function getErrorMessage(response) {
  try {
    const body = await response.json();
    return body.error || body.detail || body.message || `Ошибка сервера (${response.status}).`;
  } catch {
    return `Ошибка сервера (${response.status}).`;
  }
}

function mapGenerations(generations, previous = []) {
  return generations.map((generation) => {
    const model = MODELS.find(({ id }) => id === generation.model);
    const old = previous.find(({ id }) => id === generation.id);
    return {
      id: generation.id,
      model: generation.model,
      name: generation.model_name || model?.name || generation.model,
      color: model?.color || 'blue',
      status: generation.status === 'completed'
        ? 'done'
        : generation.status === 'failed'
          ? 'error'
          : generation.status,
      audioUrl: generation.status === 'completed'
        ? `${API_URL}/api/generations/${generation.id}/audio`
        : null,
      metrics: generation.metrics || null,
      error: generation.error || null,
      rank: generation.rank ? String(generation.rank) : old?.rank || '',
    };
  });
}

function formatDuration(seconds) {
  if (!Number.isFinite(seconds)) return '—';
  return `${seconds.toFixed(2)} с`;
}

function formatMemory(bytes) {
  if (!Number.isFinite(bytes)) return '—';
  return `${(bytes / 1024 ** 3).toFixed(2)} ГБ`;
}

function GenerationCard({ result, stage, onRankChange, usedRanks, onRetry }) {
  const loading = result.status === 'queued' || result.status === 'running';
  const [downloading, setDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState('');
  const rankChoices = Array.from({ length: MODELS.length }, (_, index) => index + 1).filter(
    (rank) => !usedRanks.has(String(rank)) || String(rank) === result.rank,
  );

  const downloadGeneration = async () => {
    setDownloading(true);
    setDownloadError('');
    try {
      const response = await fetch(result.audioUrl);
      if (!response.ok) throw new Error(`Не удалось скачать аудио (${response.status}).`);
      const blob = await response.blob();
      const objectUrl = URL.createObjectURL(blob);
      const link = document.createElement('a');
      const filename = result.name
        .toLowerCase()
        .replace(/[^a-zа-яё0-9]+/gi, '-')
        .replace(/^-|-$/g, '') || 'tts';
      link.href = objectUrl;
      link.download = `${filename}-generation.wav`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    } catch (error) {
      setDownloadError(error.message);
    } finally {
      setDownloading(false);
    }
  };

  return (
    <article className={`generation-card generation-card--${result.color}`}>
      <header className="generation-card-header">
        <div className="generation-color-mark" aria-hidden="true" />
        <div>
          <span className="generation-caption">Генерация</span>
          <h2>{result.name}</h2>
        </div>
        <span className={`status-chip status-chip--${result.status}`}>
          {result.status === 'done' ? 'Готово' : loading ? 'В обработке' : result.status === 'error' ? 'Ошибка' : 'Ожидание'}
        </span>
      </header>

      {loading ? (
        <div className={`generation-wait generation-wait--${result.color}`} role="status">
          <div className="loader-orbit" aria-hidden="true"><span /></div>
          <div className="waiting-copy">
            <strong>{result.status === 'queued' ? 'В очереди на запуск' : 'Создаём аудио'}</strong>
            <span>{result.status === 'queued' ? 'Модель скоро начнёт работу' : 'Это может занять несколько минут'}</span>
          </div>
          <div className="waiting-wave" aria-hidden="true">
            {Array.from({ length: 18 }, (_, index) => <i key={index} style={{ '--bar': index }} />)}
          </div>
        </div>
      ) : result.status === 'error' ? (
        <div className="generation-error" role="alert">
          <p>{result.error}</p>
          <button type="button" className="retry-button" onClick={() => onRetry(result.id)}>
            Повторить генерацию
          </button>
        </div>
      ) : result.status === 'done' ? (
        <>
          <audio className="result-audio" controls preload="metadata" src={result.audioUrl}>
            Ваш браузер не поддерживает воспроизведение аудио.
          </audio>
          <div className="generation-actions">
            <button
              type="button"
              className="download-button"
              onClick={downloadGeneration}
              disabled={downloading}
            >
              <span aria-hidden="true">↓</span>
              {downloading ? 'Скачиваем...' : 'Скачать WAV'}
            </button>
            {downloadError && <span className="download-error" role="alert">{downloadError}</span>}
          </div>
          <details className="metrics-details">
            <summary>Метрики инференса</summary>
            <dl>
              <div><dt>Время инференса</dt><dd>{formatDuration(result.metrics.inference_seconds)}</dd></div>
              <div><dt>Длительность аудио</dt><dd>{formatDuration(result.metrics.audio_duration_seconds)}</dd></div>
              <div><dt>GPU</dt><dd>{result.metrics.gpu_model}</dd></div>
              <div><dt>Память GPU (пик, выделено)</dt><dd>{formatMemory(result.metrics.gpu_peak_memory_allocated_bytes)}</dd></div>
              <div><dt>Память GPU (пик, резерв)</dt><dd>{formatMemory(result.metrics.gpu_peak_memory_reserved_bytes)}</dd></div>
            </dl>
          </details>
          {stage === 'ranking' && (
            <label className="rank-field">
              <span>Место в рейтинге</span>
              <select value={result.rank} onChange={(event) => onRankChange(result.id, event.target.value)}>
                <option value="">Выберите место</option>
                {rankChoices.map((rank) => <option key={rank} value={rank}>{rank}</option>)}
              </select>
            </label>
          )}
        </>
      ) : (
        <div className="generation-placeholder">Результат появится здесь после запуска.</div>
      )}
    </article>
  );
}

function Leaderboard({ entries, loading, error, onRefresh }) {
  return (
    <aside className="leaderboard-sidebar" aria-labelledby="leaderboard-title">
      <header className="leaderboard-header">
        <div>
          <span className="eyebrow">Все сравнения</span>
          <h2 id="leaderboard-title">Общий рейтинг</h2>
        </div>
        <button
          className="leaderboard-refresh"
          type="button"
          onClick={onRefresh}
          disabled={loading}
          aria-label="Обновить общий рейтинг"
          title="Обновить"
        >
          ↻
        </button>
      </header>
      <p className="leaderboard-formula">
        Среднее по прогонам <span>((5 − место) / 4) / RTF</span>
      </p>
      {error ? (
        <div className="leaderboard-message leaderboard-message--error" role="status">
          <p>{error}</p>
          <button type="button" onClick={onRefresh}>Повторить</button>
        </div>
      ) : loading && entries.length === 0 ? (
        <p className="leaderboard-message" role="status">Загружаем рейтинг…</p>
      ) : (
        <ol className="leaderboard-list">
          {entries.map((entry) => {
            const model = MODELS.find(({ id }) => id === entry.model);
            return (
              <li className="leaderboard-entry" key={entry.model}>
                <span className={`leaderboard-rank${entry.rank === 1 ? ' leaderboard-rank--first' : ''}`}>
                  {entry.rank ?? '—'}
                </span>
                <div className="leaderboard-model">
                  <span className={`leaderboard-model-name model-text--${model?.color || 'blue'}`}>
                    {entry.model_name}
                  </span>
                  {entry.votes > 0 ? (
                    <span className="leaderboard-stats">
                      {entry.votes} оценок · RTF {entry.rtf?.toFixed(3) ?? '—'}
                    </span>
                  ) : (
                    <span className="leaderboard-stats">Пока нет оценок</span>
                  )}
                </div>
                <span className="leaderboard-score" title="Средний балл прогона: нормированная оценка / RTF">
                  {entry.combined_score == null ? '—' : entry.combined_score.toFixed(2)}
                </span>
              </li>
            );
          })}
        </ol>
      )}
      <footer className="leaderboard-footer">
        <span>Чем выше итоговый балл, тем лучше.</span>
        <span>RTF = инференс / длительность аудио</span>
      </footer>
    </aside>
  );
}

export default function App() {
  const [page, setPage] = useState('setup');
  const [text, setText] = useState('');
  const [referenceText, setReferenceText] = useState('');
  const [referenceAudio, setReferenceAudio] = useState(null);
  const [referenceAudioUrl, setReferenceAudioUrl] = useState('');
  const [recording, setRecording] = useState(false);
  const [requestingRecording, setRequestingRecording] = useState(false);
  const [recordingError, setRecordingError] = useState('');
  const [results, setResults] = useState(INITIAL_RESULTS);
  const [error, setError] = useState('');
  const [submission, setSubmission] = useState(null);
  const [requestId, setRequestId] = useState(null);
  const [creatingRequest, setCreatingRequest] = useState(false);
  const [savingRanking, setSavingRanking] = useState(false);
  const [leaderboard, setLeaderboard] = useState([]);
  const [leaderboardLoading, setLeaderboardLoading] = useState(true);
  const [leaderboardError, setLeaderboardError] = useState('');
  const controller = useRef(null);
  const recorder = useRef(null);
  const recordingStream = useRef(null);
  const referenceFileInput = useRef(null);
  const referenceAudioUrlRef = useRef('');

  const updateReferenceAudio = (file) => {
    if (referenceAudioUrlRef.current) URL.revokeObjectURL(referenceAudioUrlRef.current);
    referenceAudioUrlRef.current = file ? URL.createObjectURL(file) : '';
    setReferenceAudio(file);
    setReferenceAudioUrl(referenceAudioUrlRef.current);
  };

  const requestLeaderboard = useCallback(async (signal) => {
    const response = await fetch(`${API_URL}/api/leaderboard`, { signal });
    if (!response.ok) throw new Error(await getErrorMessage(response));
    return response.json();
  }, []);

  const refreshLeaderboard = useCallback(async () => {
    setLeaderboardLoading(true);
    try {
      setLeaderboard(await requestLeaderboard());
      setLeaderboardError('');
    } catch (loadError) {
      setLeaderboardError(loadError.message);
    } finally {
      setLeaderboardLoading(false);
    }
  }, [requestLeaderboard]);

  useEffect(() => () => {
    controller.current?.abort();
    if (referenceAudioUrlRef.current) URL.revokeObjectURL(referenceAudioUrlRef.current);
    if (recorder.current?.state === 'recording') recorder.current.onstop = null;
    recorder.current?.stop();
    recordingStream.current?.getTracks().forEach((track) => track.stop());
  }, []);

  useEffect(() => {
    const leaderboardController = new AbortController();
    requestLeaderboard(leaderboardController.signal)
      .then(setLeaderboard)
      .catch((loadError) => {
        if (loadError.name !== 'AbortError') setLeaderboardError(loadError.message);
      })
      .finally(() => {
        if (!leaderboardController.signal.aborted) setLeaderboardLoading(false);
      });
    return () => leaderboardController.abort();
  }, [requestLeaderboard]);

  const pollRequest = async (id, signal) => {
    const startedAt = Date.now();
    while (Date.now() - startedAt < MAX_POLL_TIME_MS) {
      try {
        await wait(POLL_INTERVAL_MS, signal);
        const response = await fetch(`${API_URL}/api/generation-requests/${id}`, { signal });
        if (!response.ok) throw new Error(await getErrorMessage(response));
        const request = await response.json();
        setResults((current) => mapGenerations(request.generations, current));
        setError('');
        if (request.status === 'completed' || request.status === 'failed') {
          setPage('results');
          return;
        }
      } catch (pollError) {
        if (pollError.name === 'AbortError') return;
        setError(`Пока нет связи с backend: ${pollError.message}. Продолжаем проверять статус.`);
      }
    }
    setError('Истекло время ожидания backend. Можно начать новый тест.');
    setPage('results');
  };

  const startRecording = async () => {
    setRecordingError('');
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
      setRecordingError('Запись аудио не поддерживается этим браузером.');
      return;
    }

    setRequestingRecording(true);
    let stream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      recordingStream.current = stream;
      const chunks = [];
      const audioRecorder = new MediaRecorder(stream);
      recorder.current = audioRecorder;
      audioRecorder.ondataavailable = (event) => {
        if (event.data.size > 0) chunks.push(event.data);
      };
      audioRecorder.onstop = async () => {
        setRecording(false);
        stream.getTracks().forEach((track) => track.stop());
        recordingStream.current = null;
        recorder.current = null;
        if (!chunks.length) {
          setRecordingError('Не удалось записать аудио. Попробуйте ещё раз.');
          return;
        }

        let audioContext;
        try {
          audioContext = new AudioContext();
          const recordedBlob = new Blob(chunks, { type: audioRecorder.mimeType });
          const audioBuffer = await audioContext.decodeAudioData(await recordedBlob.arrayBuffer());
          const channelCount = audioBuffer.numberOfChannels;
          const bytesPerSample = 2;
          const dataLength = audioBuffer.length * channelCount * bytesPerSample;
          const wavBuffer = new ArrayBuffer(44 + dataLength);
          const view = new DataView(wavBuffer);
          const writeString = (offset, value) => {
            for (let index = 0; index < value.length; index += 1) {
              view.setUint8(offset + index, value.charCodeAt(index));
            }
          };

          writeString(0, 'RIFF');
          view.setUint32(4, 36 + dataLength, true);
          writeString(8, 'WAVE');
          writeString(12, 'fmt ');
          view.setUint32(16, 16, true);
          view.setUint16(20, 1, true);
          view.setUint16(22, channelCount, true);
          view.setUint32(24, audioBuffer.sampleRate, true);
          view.setUint32(28, audioBuffer.sampleRate * channelCount * bytesPerSample, true);
          view.setUint16(32, channelCount * bytesPerSample, true);
          view.setUint16(34, bytesPerSample * 8, true);
          writeString(36, 'data');
          view.setUint32(40, dataLength, true);

          const channels = Array.from(
            { length: channelCount },
            (_, channel) => audioBuffer.getChannelData(channel),
          );
          let offset = 44;
          for (let sample = 0; sample < audioBuffer.length; sample += 1) {
            for (let channel = 0; channel < channelCount; channel += 1) {
              const value = Math.max(-1, Math.min(1, channels[channel][sample]));
              view.setInt16(offset, value < 0 ? value * 0x8000 : value * 0x7fff, true);
              offset += bytesPerSample;
            }
          }

          updateReferenceAudio(new File([wavBuffer], 'reference-recording.wav', { type: 'audio/wav' }));
          if (referenceFileInput.current) referenceFileInput.current.value = '';
        } catch (conversionError) {
          setRecordingError(`Не удалось преобразовать запись в WAV: ${conversionError.message}`);
        } finally {
          if (audioContext) await audioContext.close();
        }
      };
      audioRecorder.start();
      setRecording(true);
      updateReferenceAudio(null);
      if (referenceFileInput.current) referenceFileInput.current.value = '';
    } catch (recordError) {
      stream?.getTracks().forEach((track) => track.stop());
      recordingStream.current = null;
      recorder.current = null;
      setRecordingError(`Не удалось начать запись: ${recordError.message}`);
    } finally {
      setRequestingRecording(false);
    }
  };

  const stopRecording = () => {
    if (recorder.current?.state === 'recording') recorder.current.stop();
  };

  const resetReferenceAudio = () => {
    updateReferenceAudio(null);
    setRecordingError('');
    if (referenceFileInput.current) referenceFileInput.current.value = '';
  };

  const startGenerations = async (event) => {
    event.preventDefault();
    setError('');
    if (!text.trim()) {
      setError('Введите текст для озвучивания.');
      return;
    }
    if (!referenceAudio) {
      setError('Загрузите референс-аудио в формате WAV.');
      return;
    }
    if (referenceAudio.type && referenceAudio.type !== 'audio/wav' && !referenceAudio.name.toLowerCase().endsWith('.wav')) {
      setError('Референс-аудио должно быть в формате WAV.');
      return;
    }
    if (!referenceText.trim()) {
      setError('Введите текст референс-аудио: он нужен Audio-8 и OmniVoice.');
      return;
    }

    const formData = new FormData();
    formData.append('text', text.trim());
    formData.append('reference_text', referenceText.trim());
    formData.append('reference_audio', referenceAudio);

    setCreatingRequest(true);
    try {
      const response = await fetch(`${API_URL}/api/generation-requests`, {
        method: 'POST',
        body: formData,
      });
      if (!response.ok) throw new Error(await getErrorMessage(response));
      const request = await response.json();
      const requestController = new AbortController();
      controller.current = requestController;
      setRequestId(request.id);
      setResults(mapGenerations(request.generations));
      setSubmission(null);
      setPage('generating');
      await pollRequest(request.id, requestController.signal);
    } catch (requestError) {
      setError(requestError.message);
    } finally {
      setCreatingRequest(false);
    }
  };

  const retryGeneration = async (generationId) => {
    if (!requestId) return;
    setError('');
    try {
      const response = await fetch(
        `${API_URL}/api/generation-requests/${requestId}/generations/${generationId}/retry`,
        { method: 'POST' },
      );
      if (!response.ok) throw new Error(await getErrorMessage(response));
      const requestController = new AbortController();
      controller.current = requestController;
      setResults((current) => current.map((result) => (
        result.id === generationId
          ? { ...result, status: 'queued', error: null, audioUrl: null, metrics: null }
          : result
      )));
      setPage('generating');
      await pollRequest(requestId, requestController.signal);
    } catch (retryError) {
      setError(retryError.message);
    }
  };

  const cancelAndReset = () => {
    controller.current?.abort();
    setResults(INITIAL_RESULTS);
    setSubmission(null);
    setRequestId(null);
    setError('');
    setPage('setup');
  };

  const openRanking = () => {
    if (results.every((result) => result.status === 'done')) {
      setPage('ranking');
      return;
    }
    setError('Сначала дождитесь завершения всех генераций или повторите неудачные.');
  };

  const updateRank = (id, rank) => {
    setResults((current) => current.map((result) => (
      result.id === id ? { ...result, rank } : rank && result.rank === rank ? { ...result, rank: '' } : result
    )));
  };

  const submitRanking = async (event) => {
    event.preventDefault();
    if (new Set(results.map((result) => result.rank)).size !== MODELS.length || results.some((result) => !result.rank)) {
      setError(`Назначьте уникальное место от 1 до ${MODELS.length} каждой генерации.`);
      return;
    }

    setSavingRanking(true);
    try {
      const response = await fetch(`${API_URL}/api/generation-requests/${requestId}/rankings`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ranks: results.map(({ id, rank }) => ({
            generation_id: id,
            rank: Number(rank),
          })),
        }),
      });
      if (!response.ok) throw new Error(await getErrorMessage(response));
      await refreshLeaderboard();
      setSubmission({
        generations: results.map(({ model, name, rank, metrics }) => ({
          model,
          model_name: name,
          rank: Number(rank),
          metrics,
        })),
      });
      setError('');
      setPage('complete');
    } catch (submitError) {
      setError(submitError.message);
    } finally {
      setSavingRanking(false);
    }
  };

  const usedRanks = new Set(results.map((result) => result.rank).filter(Boolean));
  const completedCount = results.filter((result) => result.status === 'done').length;
  const failedCount = results.filter((result) => result.status === 'error').length;

  return (
    <div className="app-shell">
      <header className="topbar">
        <a className="brand" href="#" onClick={(event) => event.preventDefault()} aria-label="Сравнение TTS">
          <span className="brand-mark">TTS</span>
          <span>Сравнение голосов</span>
        </a>
        <span className="topbar-note">Слепое сравнение моделей</span>
      </header>

      <div className="workspace-shell">
        <Leaderboard
          entries={leaderboard}
          loading={leaderboardLoading}
          error={leaderboardError}
          onRefresh={refreshLeaderboard}
        />
        <main className="main-shell">
        {page === 'setup' && (
          <section className="setup-layout">
            <div className="page-intro">
              <span className="eyebrow">01 / Данные для инференса</span>
              <h1>Проверим, как звучит ваш текст</h1>
              <p>Задайте текст и образец голоса. Пять моделей сгенерируют аудио для сравнения.</p>
            </div>
            <form className="setup-form panel" onSubmit={startGenerations}>
              <label className="field">
                <span>Текст для озвучивания</span>
                <textarea
                  value={text}
                  onChange={(event) => setText(event.target.value)}
                  maxLength={1000}
                  placeholder="Введите фразу для генерации..."
                  required
                />
              </label>
              <div className="form-grid">
                <label className="field">
                  <span>Транскрипт референс-аудио</span>
                  <textarea
                    className="reference-textarea"
                    value={referenceText}
                    onChange={(event) => setReferenceText(event.target.value)}
                    maxLength={1000}
                    placeholder="Что произносится в референсной записи?"
                    required
                  />
                  <small>Нужен для Audio-8 и OmniVoice.</small>
                </label>
                <label className="field">
                  <span>Референс-аудио (WAV)</span>
                  <input
                    ref={referenceFileInput}
                    className="file-input"
                    type="file"
                    accept=".wav,audio/wav"
                    disabled={recording || requestingRecording}
                    onChange={(event) => {
                      setRecordingError('');
                      updateReferenceAudio(event.target.files?.[0] || null);
                    }}
                  />
                  <div className="recording-actions">
                    <button
                      className="secondary-button"
                      type="button"
                      onClick={recording ? stopRecording : startRecording}
                      disabled={requestingRecording}
                    >
                      {recording ? 'Остановить запись' : requestingRecording ? 'Подключаем микрофон…' : 'Записать с микрофона'}
                    </button>
                    {recording && <span className="recording-indicator" role="status">Идёт запись…</span>}
                  </div>
                  <small>
                    {referenceAudio
                      ? `${referenceAudio.name} · ${(referenceAudio.size / 1024 / 1024).toFixed(1)} МБ`
                      : 'Загрузите WAV или запишите образец голоса с микрофона.'}
                  </small>
                  {recordingError && <span className="recording-error" role="alert">{recordingError}</span>}
                  {referenceAudioUrl && (
                    <div className="reference-preview">
                      <audio className="result-audio" controls preload="metadata" src={referenceAudioUrl}>
                        Ваш браузер не поддерживает воспроизведение аудио.
                      </audio>
                      <button className="secondary-button" type="button" onClick={resetReferenceAudio}>
                        Сбросить аудио
                      </button>
                    </div>
                  )}
                </label>
              </div>
              <div className="model-list" aria-label="Модели для сравнения">
                {MODELS.map((model) => (
                  <span className={`model-pill model-pill--${model.color}`} key={model.id}>
                    <i />{model.name}
                  </span>
                ))}
              </div>
              {error && <p className="form-error" role="alert">{error}</p>}
              <button className="primary-button" type="submit" disabled={creatingRequest}>
                {creatingRequest ? 'Отправляем данные...' : `Запустить ${MODELS.length} генераций`} <span aria-hidden="true">→</span>
              </button>
              <p className="privacy-note">Файл загружается один раз в локальный backend, который отправляет задания в inference.</p>
            </form>
          </section>
        )}

        {(page === 'generating' || page === 'results' || page === 'ranking') && (
          <section className="results-layout">
            <div className="results-heading">
              <div className="page-intro">
                <span className="eyebrow">{page === 'ranking' ? '03 / Оценка' : '02 / Результаты генерации'}</span>
                <h1>{page === 'ranking' ? 'Расставьте генерации по местам' : 'Слушайте и сравнивайте'}</h1>
                <p>{page === 'ranking'
                  ? `Назначьте каждому варианту уникальное место: 1 — лучший, ${MODELS.length} — наименее предпочтительный.`
                  : 'Каждая модель генерирует независимо. Прослушайте результаты, когда они будут готовы.'}</p>
              </div>
              <button className="secondary-button" type="button" onClick={cancelAndReset}>Новый тест</button>
            </div>
            {page !== 'ranking' && (
              <div className="overall-status" role="status">
                <span>{page === 'generating' ? 'Генерации выполняются' : 'Генерации завершены'}</span>
                <span>{completedCount} из {MODELS.length} готово{failedCount ? ` · ${failedCount} с ошибкой` : ''}</span>
              </div>
            )}
            {page === 'ranking' && (
              <div className="prompt-summary"><span>Текст генерации</span><p>{text}</p></div>
            )}
            <div className="generation-grid">
              {results.map((result) => (
                <GenerationCard
                  key={result.id}
                  result={result}
                  stage={page}
                  onRankChange={updateRank}
                  usedRanks={usedRanks}
                  onRetry={retryGeneration}
                />
              ))}
            </div>
            {error && <p className="form-error" role="alert">{error}</p>}
            {page === 'generating' && <p className="waiting-footnote">Можно наблюдать за каждой моделью отдельно. Не закрывайте страницу до окончания.</p>}
            {page === 'results' && (
              <button
                className="primary-button results-action"
                type="button"
                onClick={openRanking}
                disabled={!results.every((result) => result.status === 'done')}
              >
                Перейти к оценке <span aria-hidden="true">→</span>
              </button>
            )}
            {page === 'ranking' && (
              <form className="ranking-footer" onSubmit={submitRanking}>
                <span>Оценки будут связаны с сохранёнными метриками инференса.</span>
                <button className="primary-button" type="submit" disabled={savingRanking}>
                  {savingRanking ? 'Сохраняем...' : 'Сохранить оценки'} <span aria-hidden="true">→</span>
                </button>
              </form>
            )}
          </section>
        )}

        {page === 'complete' && submission && (
          <section className="complete-panel panel">
            <div className="complete-icon" aria-hidden="true">✓</div>
            <span className="eyebrow">04 / Готово</span>
            <h1>Рейтинг сохранён</h1>
            <p>Оценки сохранены в backend и связаны с пятью генерациями и их метриками.</p>
            <ol className="final-ranking">
              {[...submission.generations].sort((a, b) => a.rank - b.rank).map((generation) => (
                <li key={generation.model}>
                  <span className={`rank-dot rank-dot--${MODELS.find((model) => model.id === generation.model).color}`}>{generation.rank}</span>
                  <span>{generation.model_name}</span>
                  <small>{formatDuration(generation.metrics.inference_seconds)} инференс</small>
                </li>
              ))}
            </ol>
            <p className="privacy-note">Аудиофайлы и входной референс хранятся в S3-совместимом хранилище.</p>
            <button className="primary-button" type="button" onClick={cancelAndReset}>Начать новый тест</button>
          </section>
        )}
        </main>
      </div>
    </div>
  );
}
