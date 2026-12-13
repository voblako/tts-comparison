import { useEffect, useRef, useState } from 'react';
import './App.css';

const API_URL = (
  import.meta.env.VITE_INFERENCE_API_URL
  || 'https://iamsoloma--example-tts-webapp-fastapi-app.us-east.modal.run'
).replace(/\/+$/, '');
const POLL_INTERVAL_MS = 2000;
const MAX_POLL_TIME_MS = 15 * 60 * 1000;

const MODELS = [
  { id: 'audio8', name: 'Audio-8', color: 'red' },
  { id: 'zonos3-mini', name: 'ZONOS3 Mini', color: 'green' },
  { id: 'voxcpm2', name: 'VoxCPM2', color: 'blue' },
  { id: 'omnivoice', name: 'OmniVoice', color: 'yellow' },
];

const INITIAL_RESULTS = MODELS.map((model) => ({
  ...model,
  status: 'idle',
  callId: null,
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
    return body.detail || body.message || `Ошибка сервера (${response.status}).`;
  } catch {
    return `Ошибка сервера (${response.status}).`;
  }
}

async function generate(model, text, referenceText, referenceAudio, signal, onCallId) {
  const formData = new FormData();
  formData.append('model', model.id);
  formData.append('text', text);
  formData.append('reference_text', referenceText);
  formData.append('reference_audio', referenceAudio);

  const submitResponse = await fetch(`${API_URL}/generate`, {
    method: 'POST',
    body: formData,
    signal,
  });
  if (!submitResponse.ok) {
    throw new Error(await getErrorMessage(submitResponse));
  }

  const { call_id: callId } = await submitResponse.json();
  if (!callId) throw new Error('Сервер не вернул идентификатор генерации.');
  onCallId(callId);

  const startedAt = Date.now();
  while (Date.now() - startedAt < MAX_POLL_TIME_MS) {
    await wait(POLL_INTERVAL_MS, signal);
    const resultResponse = await fetch(`${API_URL}/result/${encodeURIComponent(callId)}`, { signal });

    if (resultResponse.status === 202) continue;
    if (!resultResponse.ok) {
      throw new Error(await getErrorMessage(resultResponse));
    }

    const inferenceSeconds = resultResponse.headers.get('X-Inference-Seconds');
    const audioDurationSeconds = resultResponse.headers.get('X-Audio-Duration-Seconds');
    const peakAllocatedBytes = resultResponse.headers.get('X-GPU-Peak-Memory-Allocated-Bytes');
    const peakReservedBytes = resultResponse.headers.get('X-GPU-Peak-Memory-Reserved-Bytes');
    if ([inferenceSeconds, audioDurationSeconds, peakAllocatedBytes, peakReservedBytes].some((value) => value === null)) {
      throw new Error('Сервер вернул неполные метрики инференса.');
    }

    const metrics = {
      inference_seconds: Number(inferenceSeconds),
      audio_duration_seconds: Number(audioDurationSeconds),
      gpu_model: resultResponse.headers.get('X-GPU-Model') || 'unavailable',
      gpu_peak_memory_allocated_bytes: Number(peakAllocatedBytes),
      gpu_peak_memory_reserved_bytes: Number(peakReservedBytes),
    };

    if (Object.values(metrics).some((value) => typeof value === 'number' && !Number.isFinite(value))) {
      throw new Error('Сервер вернул неполные метрики инференса.');
    }

    return { audio: await resultResponse.blob(), callId, metrics };
  }

  throw new Error('Превышено время ожидания генерации. Попробуйте запустить её ещё раз.');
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
  const rankChoices = [1, 2, 3, 4].filter(
    (rank) => !usedRanks.has(String(rank)) || String(rank) === result.rank,
  );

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

export default function App() {
  const [page, setPage] = useState('setup');
  const [text, setText] = useState('');
  const [referenceText, setReferenceText] = useState('');
  const [referenceAudio, setReferenceAudio] = useState(null);
  const [results, setResults] = useState(INITIAL_RESULTS);
  const [error, setError] = useState('');
  const [submission, setSubmission] = useState(null);
  const controller = useRef(null);
  const objectUrls = useRef(new Set());

  const clearAudioUrls = () => {
    objectUrls.current.forEach((url) => URL.revokeObjectURL(url));
    objectUrls.current.clear();
  };

  useEffect(() => () => {
    controller.current?.abort();
    objectUrls.current.forEach((url) => URL.revokeObjectURL(url));
  }, []);

  const setResult = (id, updates) => {
    setResults((current) => current.map((result) => (
      result.id === id ? { ...result, ...updates } : result
    )));
  };

  const runGeneration = async (model, signal) => {
    setResult(model.id, { status: 'queued', error: null, audioUrl: null, metrics: null });
    try {
      setResult(model.id, { status: 'running' });
      const generated = await generate(
        model,
        text.trim(),
        referenceText.trim(),
        referenceAudio,
        signal,
        (callId) => setResult(model.id, { callId, status: 'running' }),
      );
      const audioUrl = URL.createObjectURL(generated.audio);
      objectUrls.current.add(audioUrl);
      setResult(model.id, {
        status: 'done',
        callId: generated.callId,
        audioUrl,
        metrics: generated.metrics,
      });
    } catch (generationError) {
      if (generationError.name !== 'AbortError') {
        setResult(model.id, { status: 'error', error: generationError.message });
      }
    }
  };

  const startGenerations = async (event) => {
    event.preventDefault();
    setError('');
    if (!API_URL) {
      setError('Не задан адрес инференса. Укажите VITE_INFERENCE_API_URL и перезапустите frontend.');
      return;
    }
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

    clearAudioUrls();
    setResults(INITIAL_RESULTS);
    setSubmission(null);
    setPage('generating');
    const requestController = new AbortController();
    controller.current = requestController;
    await Promise.all(MODELS.map((model) => runGeneration(model, requestController.signal)));
    if (!requestController.signal.aborted) setPage('results');
  };

  const retryGeneration = async (modelId) => {
    const model = MODELS.find(({ id }) => id === modelId);
    if (!model) return;
    const requestController = new AbortController();
    controller.current = requestController;
    await runGeneration(model, requestController.signal);
  };

  const cancelAndReset = () => {
    controller.current?.abort();
    clearAudioUrls();
    setResults(INITIAL_RESULTS);
    setSubmission(null);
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

  const submitRanking = (event) => {
    event.preventDefault();
    if (new Set(results.map((result) => result.rank)).size !== MODELS.length || results.some((result) => !result.rank)) {
      setError('Назначьте уникальное место от 1 до 4 каждой генерации.');
      return;
    }

    setSubmission({
      text: text.trim(),
      reference_text: referenceText.trim(),
      generations: results.map(({ id, name, callId, rank, metrics }) => ({
        model: id,
        model_name: name,
        call_id: callId,
        rank: Number(rank),
        metrics,
      })),
    });
    setError('');
    setPage('complete');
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

      <main className="main-shell">
        {page === 'setup' && (
          <section className="setup-layout">
            <div className="page-intro">
              <span className="eyebrow">01 / Данные для инференса</span>
              <h1>Проверим, как звучит ваш текст</h1>
              <p>Задайте текст и образец голоса. Четыре модели сгенерируют аудио для сравнения.</p>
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
                    className="file-input"
                    type="file"
                    accept=".wav,audio/wav"
                    onChange={(event) => setReferenceAudio(event.target.files?.[0] || null)}
                    required
                  />
                  <small>{referenceAudio ? `${referenceAudio.name} · ${(referenceAudio.size / 1024 / 1024).toFixed(1)} МБ` : 'Загрузите образец голоса в формате WAV.'}</small>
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
              <button className="primary-button" type="submit">
                Запустить 4 генерации <span aria-hidden="true">→</span>
              </button>
              <p className="privacy-note">Аудио и текст отправляются на настроенный сервер инференса.</p>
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
                  ? 'Назначьте каждому варианту уникальное место: 1 — лучший, 4 — наименее предпочтительный.'
                  : 'Каждая модель генерирует независимо. Прослушайте результаты, когда они будут готовы.'}</p>
              </div>
              <button className="secondary-button" type="button" onClick={cancelAndReset}>Новый тест</button>
            </div>
            {page !== 'ranking' && (
              <div className="overall-status" role="status">
                <span>{page === 'generating' ? 'Генерации выполняются' : 'Генерации завершены'}</span>
                <span>{completedCount} из 4 готово{failedCount ? ` · ${failedCount} с ошибкой` : ''}</span>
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
                <button className="primary-button" type="submit">Сохранить оценки <span aria-hidden="true">→</span></button>
              </form>
            )}
          </section>
        )}

        {page === 'complete' && submission && (
          <section className="complete-panel panel">
            <div className="complete-icon" aria-hidden="true">✓</div>
            <span className="eyebrow">04 / Готово</span>
            <h1>Рейтинг сохранён</h1>
            <p>Оценки и метрики всех четырёх генераций собраны и готовы к отправке на backend.</p>
            <ol className="final-ranking">
              {[...submission.generations].sort((a, b) => a.rank - b.rank).map((generation) => (
                <li key={generation.model}>
                  <span className={`rank-dot rank-dot--${MODELS.find((model) => model.id === generation.model).color}`}>{generation.rank}</span>
                  <span>{generation.model_name}</span>
                  <small>{formatDuration(generation.metrics.inference_seconds)} инференс</small>
                </li>
              ))}
            </ol>
            <p className="privacy-note">Подключение endpoint для передачи рейтинга будет добавлено вместе с backend.</p>
            <button className="primary-button" type="button" onClick={cancelAndReset}>Начать новый тест</button>
          </section>
        )}
      </main>
    </div>
  );
}
