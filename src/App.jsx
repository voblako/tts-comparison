import { useState } from 'react';
import './App.css';

// Демонстрационные данные. Позже они будут заменены ответом API.
// model_name — название модели, которое должен передавать backend.
const comparisons = [
  {
    id: '03',
    candidates: [
      { label: 'A', model_name: 'Модель A', generation_id: 'gen_a71f92', audio_url: '' },
      { label: 'B', model_name: 'Модель B', generation_id: 'gen_b82e13', audio_url: '' },
    ],
  },
  {
    id: '04',
    candidates: [
      { label: 'A', model_name: 'Модель A', generation_id: 'gen_c43d18', audio_url: '' },
      { label: 'B', model_name: 'Модель B', generation_id: 'gen_d51e29', audio_url: '' },
    ],
  },
  {
    id: '05',
    candidates: [
      { label: 'A', model_name: 'Модель A', generation_id: 'gen_e62f30', audio_url: '' },
      { label: 'B', model_name: 'Модель B', generation_id: 'gen_f73a41', audio_url: '' },
    ],
  },
];

const reference = {
  transcript: 'Здравствуйте, меня зовут Алексей. Рад с вами познакомиться.',
  audio_url: '',
};

const initialText = 'Сегодня отличная погода, и мы отправимся на прогулку по городу.';

function Icon({ name, size = 18 }) {
  const common = {
    width: size,
    height: size,
    viewBox: '0 0 24 24',
    fill: 'none',
    stroke: 'currentColor',
    strokeWidth: 1.8,
    strokeLinecap: 'round',
    strokeLinejoin: 'round',
    'aria-hidden': true,
  };

  const paths = {
    mic: <><rect x="9" y="3" width="6" height="12" rx="3" /><path d="M5.5 11.5a6.5 6.5 0 0 0 13 0M12 18v3m-4 0h8" /></>,
    text: <><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" /><path d="M14 2v6h6M8 13h8M8 17h8" /></>,
    play: <path d="m8 5 11 7-11 7z" fill="currentColor" stroke="none" />,
    pause: <><path d="M8 5h3v14H8zM15 5h3v14h-3z" fill="currentColor" stroke="none" /></>,
    check: <path d="m5 12 4 4L19 6" />,
    arrow: <><path d="M5 12h14M13 6l6 6-6 6" /></>,
    back: <><path d="M19 12H5M11 18l-6-6 6-6" /></>,
    send: <><path d="m22 2-7 20-4-9-9-4Z" /><path d="M22 2 11 13" /></>,
  };

  return <svg {...common}>{paths[name] || null}</svg>;
}

function AudioPlayer({ src, compact = false }) {
  const [playing, setPlaying] = useState(false);
  const [progress, setProgress] = useState(0);
  const [duration, setDuration] = useState(0);

  const formatTime = (seconds) => {
    if (!Number.isFinite(seconds)) return '0:00';
    const mins = Math.floor(seconds / 60);
    const secs = Math.floor(seconds % 60).toString().padStart(2, '0');
    return `${mins}:${secs}`;
  };

  const bars = Array.from({ length: compact ? 22 : 30 }, (_, index) => 7 + ((index * 13 + 9) % 17));

  return (
    <div className={`audio-player ${compact ? 'audio-player--compact' : ''} ${!src ? 'audio-player--unavailable' : ''}`}>
      <audio
        src={src || undefined}
        preload="metadata"
        onPlay={() => setPlaying(true)}
        onPause={() => setPlaying(false)}
        onTimeUpdate={(event) => setProgress(event.currentTarget.currentTime)}
        onLoadedMetadata={(event) => setDuration(event.currentTarget.duration)}
        onDurationChange={(event) => setDuration(event.currentTarget.duration)}
        onEnded={() => setPlaying(false)}
      />
      <button
        className="play-button"
        type="button"
        aria-label={playing ? 'Пауза' : 'Воспроизвести'}
        disabled={!src}
        onClick={(event) => {
          const audio = event.currentTarget.parentElement.querySelector('audio');
          if (!audio) return;
          if (audio.paused) audio.play().catch(() => setPlaying(false));
          else audio.pause();
        }}
      >
        <Icon name={playing ? 'pause' : 'play'} size={compact ? 15 : 18} />
      </button>
      <div className="audio-track">
        <div className="waveform" aria-hidden="true">
          {bars.map((height, index) => <span key={index} style={{ height: `${height}px` }} />)}
        </div>
        <div className="audio-timeline">
          <span>{formatTime(progress)}</span>
          <input
            aria-label="Позиция аудио"
            type="range"
            min="0"
            max={duration || 0}
            value={Math.min(progress, duration || 0)}
            disabled={!src || !duration}
            onChange={(event) => {
              const audio = event.currentTarget.closest('.audio-player').querySelector('audio');
              if (audio) audio.currentTime = Number(event.target.value);
            }}
          />
          <span>{formatTime(duration)}</span>
        </div>
      </div>
      {!src && <span className="audio-unavailable">Аудио не подключено</span>}
    </div>
  );
}

function ModelCard({ candidate, selected, onChoose }) {
  const modelName = candidate.model_name || candidate.model || `Модель ${candidate.label}`;

  return (
    <article className={`candidate-card ${selected ? 'candidate-card--selected' : ''}`}>
      <div className="candidate-heading">
        <div className={`candidate-letter candidate-letter--${candidate.label.toLowerCase()}`}>
          {candidate.label}
        </div>
        <div className="candidate-title">
          <span className="candidate-kicker">Вариант {candidate.label}</span>
          <h3 title={modelName}>{modelName}</h3>
        </div>
        <span className={`selected-mark ${selected ? 'selected-mark--visible' : ''}`} aria-hidden={!selected}><Icon name="check" size={13} /> Выбрано</span>
      </div>
      <AudioPlayer src={candidate.audio_url} compact />
      <button
        className={`choice-button ${selected ? 'choice-button--selected' : ''}`}
        type="button"
        aria-pressed={selected}
        onClick={() => onChoose(candidate.label)}
      >
        {selected ? 'Ваш выбор' : `Выбрать ${candidate.label}`}
      </button>
    </article>
  );
}

export default function App() {
  const [page, setPage] = useState('start');
  const [index, setIndex] = useState(0);
  const [choice, setChoice] = useState(null);
  const [draftText, setDraftText] = useState(initialText);
  const [testText, setTestText] = useState('');
  const [notice, setNotice] = useState('');

  const comparison = comparisons[index];
  const progress = ((index + 1) / comparisons.length) * 100;

  const startTest = (event) => {
    event.preventDefault();
    const cleanText = draftText.trim();

    if (!cleanText) {
      setNotice('Сначала введите текст для озвучивания.');
      return;
    }

    setTestText(cleanText);
    setIndex(0);
    setChoice(null);
    setNotice('');
    setPage('test');
  };

  const finishTest = () => {
    setPage('start');
    setIndex(0);
    setChoice(null);
    setTestText('');
    setNotice('Тест завершён. Можно начать новое сравнение.');
  };

  const choose = (label) => setChoice(label);

  const nextComparison = () => {
    if (!choice) return;

    if (index >= comparisons.length - 1) {
      finishTest();
      return;
    }

    setIndex((previous) => previous + 1);
    setChoice(null);
  };

  return (
    <div className={`app-shell app-shell--${page}`}>
      <header className="topbar">
        <div className="topbar-inner">
          <div className="brand">
            <div className="brand-mark">TTS</div>
            <div className="brand-name">Сравнение TTS</div>
          </div>
          <div className="demo-badge"><span /> Демо-режим</div>
        </div>
      </header>

      {page === 'start' ? (
        <main className="main-shell start-shell">
          <section className="start-heading">
            <div className="eyebrow">Подготовка тестирования</div>
            <h1>Подготовьте текст для сравнения</h1>
            <p>Сначала прослушайте эталонную запись, затем введите фразу, которую будут озвучивать модели.</p>
          </section>

          <section className="panel reference-panel start-reference">
            <div className="panel-heading">
              <div className="panel-icon panel-icon--blue"><Icon name="mic" size={19} /></div>
              <div className="panel-heading-copy">
                <h2>Оригинальная запись</h2>
                <p>Эталонный голос и расшифровка</p>
              </div>
              <span className="reference-tag">Эталон</span>
            </div>
            <AudioPlayer src={reference.audio_url} />
            <div className="transcript-block">
              <span className="field-label">Расшифровка оригинальной записи</span>
              <p>{reference.transcript}</p>
            </div>
          </section>

          <form className="panel start-form" onSubmit={startTest}>
            <label className="form-label" htmlFor="test-text">Текст для озвучивания</label>
            <p className="form-description">Один и тот же текст будет использоваться для сравниваемых моделей.</p>
            <textarea
              id="test-text"
              value={draftText}
              onChange={(event) => setDraftText(event.target.value)}
              maxLength={1000}
              placeholder="Введите текст для озвучивания..."
            />
            <div className="start-form-footer">
              <span className={`form-notice ${notice.startsWith('Сначала') ? 'form-notice--error' : ''}`} role="status">
                {notice || 'Можно изменить предложенный текст или ввести свой.'}
              </span>
              <button className="start-button" type="submit">
                Начать сравнение <Icon name="arrow" size={17} />
              </button>
            </div>
          </form>
        </main>
      ) : (
        <main className="main-shell test-shell">
          <div className="test-heading">
            <div className="test-title-block">
              <div className="eyebrow">Тестирование моделей</div>
              <h1>Сравнение голосов</h1>
            </div>
            <button className="back-button" type="button" onClick={finishTest}>
              <Icon name="back" size={17} /> <span>Завершить тест</span>
            </button>
          </div>

          <div className="test-progress-row">
            <span>Сравнение {index + 1} из {comparisons.length}</span>
            <div className="progress-track"><span style={{ width: `${progress}%` }} /></div>
          </div>

          <section className="test-prompt panel">
            <div className="prompt-label"><Icon name="text" size={15} /> Текст для озвучивания</div>
            <p>{testText}</p>
          </section>

          <section className="panel compare-panel">
            <div className="compare-panel-heading">
              <div>
                <h2>Какой вариант звучит лучше?</h2>
                <p>Прослушайте обе записи и выберите предпочтительную</p>
              </div>
            </div>

            <div className="candidate-grid">
              {comparison.candidates.map((candidate) => (
                <ModelCard
                  key={candidate.label}
                  candidate={candidate}
                  selected={choice === candidate.label}
                  onChoose={choose}
                />
              ))}
            </div>

            <div className="compare-actions">
              <p>{choice ? `Вы выбрали ${choice === 'A' ? 'первую' : 'вторую'} модель.` : 'Сначала выберите модель.'}</p>
              <button className="next-button" type="button" onClick={nextComparison} disabled={!choice}>
                {index === comparisons.length - 1 ? 'Завершить тест' : 'Следующее сравнение'}
                {index === comparisons.length - 1 ? <Icon name="check" size={16} /> : <Icon name="arrow" size={16} />}
              </button>
            </div>
          </section>
        </main>
      )}
    </div>
  );
}
