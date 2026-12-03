import type { TranscriptMessage } from "../types";
import { AiStarsIcon, MicIcon, WaveformIcon } from "./Icons";

type Props = {
  step: "greeting" | "goal";
  goal: number;
  onGoalChange: (value: number) => void;
  onOpenSettings: () => void;
  onSkip: () => void;
  onSetGoal: () => void;
  onNoGoal: () => void;
  recording: boolean;
  micAvailable: boolean;
  micError?: string;
  serverError?: string;
  transcript?: TranscriptMessage;
  onMicStart: () => void;
  onMicStop: () => void;
};

export function Onboarding({
  step,
  goal,
  onGoalChange,
  onOpenSettings,
  onSkip,
  onSetGoal,
  onNoGoal,
  recording,
  micAvailable,
  micError,
  serverError,
  transcript,
  onMicStart,
  onMicStop,
}: Props) {
  const heard = transcript?.text.trim();
  const voiceError = micError || serverError;
  const voiceText = recording
    ? "Слушаю… отпустите, чтобы отправить"
    : voiceError || (heard ? `Вы: «${heard}»` : "Скажите: «Хочу заработать 10000»");

  return (
    <div className="setup-screen" role="dialog" aria-modal="true" aria-label="Подготовка к смене">
      <div className="setup-card">
        <div className="setup-card__head">
          <div className="assistant__logo" aria-hidden="true">
            <AiStarsIcon />
          </div>
          <p>
            {step === "greeting"
              ? "Привет! Предлагаю настроить показ заказов перед сменой"
              : "Поставим цель на сегодняшний день?"}
          </p>
        </div>

        {step === "greeting" ? (
          <>
            <div className="assistant__voice is-static">
              <MicIcon className="waveform" />
              <span>Вы: «Поехали!»</span>
            </div>
            <div className="setup-actions">
              <button className="btn btn--primary" type="button" onClick={onOpenSettings}>
                Настроить
              </button>
              <button className="btn btn--ghost" type="button" onClick={onSkip}>
                Пропустить
              </button>
            </div>
          </>
        ) : (
          <>
            <label className="setup-goal">
              <span>Хочу заработать</span>
              <span className="setup-goal__input">
                <input
                  type="number"
                  min="0"
                  step="500"
                  value={goal}
                  onChange={(event) => onGoalChange(Number(event.target.value) || 0)}
                  aria-label="Цель на смену"
                />
                <span>₽</span>
              </span>
            </label>

            <button
              className={`assistant__voice${recording ? " is-recording" : ""}`}
              type="button"
              disabled={!micAvailable && !recording}
              aria-pressed={recording}
              aria-label={recording ? "Остановить запись" : "Сказать цель голосом"}
              onPointerDown={(event) => {
                event.preventDefault();
                event.currentTarget.setPointerCapture(event.pointerId);
                onMicStart();
              }}
              onPointerUp={(event) => {
                event.preventDefault();
                onMicStop();
              }}
              onPointerCancel={onMicStop}
            >
              {recording ? <WaveformIcon className="waveform" /> : <MicIcon className="waveform" />}
              <span aria-live="polite">{voiceText}</span>
            </button>

            <div className="setup-actions">
              <button className="btn btn--primary" type="button" onClick={onSetGoal}>
                Поставить
              </button>
              <button className="btn btn--ghost" type="button" onClick={onNoGoal}>
                Без цели
              </button>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
