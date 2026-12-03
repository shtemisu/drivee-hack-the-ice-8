import { useEffect, useRef, useState } from "react";
import type { DriverSettingsView, TranscriptMessage } from "../types";
import {
  AiStarsIcon,
  ClockIcon,
  IncomeIcon,
  MicIcon,
  RouteIcon,
  StarIcon,
  WaveformIcon,
} from "./Icons";

type Props = {
  settings: DriverSettingsView | undefined;
  quiet: boolean;
  onClose: () => void;
  onApply: (settings: DriverSettingsView) => void;
  onVoiceToggle: (enabled: boolean) => void;
  recording: boolean;
  micAvailable: boolean;
  micError?: string;
  serverError?: string;
  transcript?: TranscriptMessage;
  onMicStart: () => void;
  onMicStop: () => void;
};

type Form = {
  minPrice: number;
  earnings: number;
  distanceKm: number;
  pickupMin: number;
  rating: number;
  goal: number;
};

const DEFAULTS: Form = {
  minPrice: 300,
  earnings: 600,
  distanceKm: 5,
  pickupMin: 5,
  rating: 4.8,
  goal: 0,
};

function isEmpty(settings: DriverSettingsView | undefined) {
  return (
    !settings ||
    (settings.minPrice === 0 &&
      settings.desiredEarningsPerHour === 0 &&
      settings.maxOrderDistanceM === 0 &&
      settings.maxPickupM === 0)
  );
}

function toForm(settings: DriverSettingsView | undefined): Form {
  if (isEmpty(settings)) {
    return {
      ...DEFAULTS,
      rating: settings?.minPassengerRating || DEFAULTS.rating,
      goal: settings?.dailyEarningsGoal || 0,
    };
  }
  const value = settings as DriverSettingsView;
  return {
    minPrice: value.minPrice,
    earnings: Math.round(value.desiredEarningsPerHour),
    distanceKm: Math.round(value.maxOrderDistanceM / 100) / 10,
    pickupMin:
      value.maxPickupM > 0
        ? Math.round((value.maxPickupM * 0.143495 + 128.84) / 60)
        : 0,
    rating: value.minPassengerRating,
    goal: value.dailyEarningsGoal,
  };
}

function pickupMinutesToMeters(minutes: number) {
  return Math.max(0, Math.round((minutes * 60 - 128.84) / 0.143495));
}

export function SettingsPanel({
  settings,
  quiet,
  onClose,
  onApply,
  onVoiceToggle,
  recording,
  micAvailable,
  micError,
  serverError,
  transcript,
  onMicStart,
  onMicStop,
}: Props) {
  const [form, setForm] = useState<Form>(() => toForm(settings));
  const dirty = useRef(false);

  useEffect(() => {
    if (!dirty.current && settings) {
      setForm(toForm(settings));
    }
  }, [settings]);

  function update(field: keyof Form, raw: string) {
    const value = Number(raw);
    dirty.current = true;
    setForm((current) => ({
      ...current,
      [field]: Number.isFinite(value) ? value : 0,
    }));
  }

  function commit() {
    onApply({
      minPrice: Math.max(0, Math.round(form.minPrice)),
      desiredEarningsPerHour: Math.max(0, Math.round(form.earnings)),
      maxOrderDistanceM: Math.max(0, Math.round(form.distanceKm * 1000)),
      maxPickupM: pickupMinutesToMeters(Math.max(0, form.pickupMin)),
      ignoreZones: settings?.ignoreZones ?? [],
      priorityZones: settings?.priorityZones ?? [],
      minPassengerRating: Math.min(5, Math.max(0, form.rating)),
      dailyEarningsGoal: Math.max(0, Math.round(form.goal)),
    });
    dirty.current = false;
  }

  const heard = transcript?.text.trim();
  const voiceError = micError || serverError;
  const voiceText = recording
    ? "Слушаю… отпустите, чтобы отправить"
    : voiceError || (heard ? `Вы: «${heard}»` : "Скажите настройки голосом");

  return (
    <div className="settings-screen" role="dialog" aria-modal="true" aria-label="Опции рекомендаций">
      <header className="settings-head">
        <button className="settings-back" type="button" onClick={onClose}>
          <span aria-hidden="true">‹</span> Назад
        </button>
        <h2>Опции рекомендаций</h2>
      </header>

      <div className="settings-list">
        <div className="settings-row">
          <AiStarsIcon className="settings-row__icon" />
          <span className="settings-row__label">Голосовой ИИ-ассистент</span>
          <button
            className={`switch${quiet ? "" : " is-on"}`}
            type="button"
            aria-pressed={!quiet}
            aria-label="Голосовой ИИ-ассистент"
            onClick={() => onVoiceToggle(quiet)}
          >
            <span className="switch__knob" />
          </button>
        </div>

        <label className="settings-row">
          <span className="settings-row__ruble">₽</span>
          <span className="settings-row__label">Минимальная цена</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            step="10"
            value={form.minPrice}
            onChange={(event) => update("minPrice", event.target.value)}
            onBlur={commit}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>

        <label className="settings-row">
          <IncomeIcon className="settings-row__icon" />
          <span className="settings-row__label">Желаемый заработок в час</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            step="50"
            value={form.earnings}
            onChange={(event) => update("earnings", event.target.value)}
            onBlur={commit}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>

        <label className="settings-row">
          <RouteIcon className="settings-row__icon" />
          <span className="settings-row__label">Максимальная дистанция</span>
          <span className="settings-row__unit">
            <input
              className="settings-input"
              type="number"
              min="0"
              step="0.5"
              value={form.distanceKm}
              onChange={(event) => update("distanceKm", event.target.value)}
              onBlur={commit}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.currentTarget.blur();
                }
              }}
            />
            <span>КМ</span>
          </span>
        </label>

        <label className="settings-row">
          <ClockIcon className="settings-row__icon" />
          <span className="settings-row__label">Время подачи</span>
          <span className="settings-row__unit">
            <input
              className="settings-input"
              type="number"
              min="0"
              step="1"
              value={form.pickupMin}
              onChange={(event) => update("pickupMin", event.target.value)}
              onBlur={commit}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.currentTarget.blur();
                }
              }}
            />
            <span>МИН</span>
          </span>
        </label>

        <label className="settings-row">
          <StarIcon className="settings-row__icon" />
          <span className="settings-row__label">Минимальный рейтинг пассажира</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            max="5"
            step="0.1"
            value={form.rating}
            onChange={(event) => update("rating", event.target.value)}
            onBlur={commit}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>

        <label className="settings-row">
          <IncomeIcon className="settings-row__icon" />
          <span className="settings-row__label">Цель на смену</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            step="500"
            value={form.goal}
            onChange={(event) => update("goal", event.target.value)}
            onBlur={commit}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>
      </div>

      <div className="settings-assistant">
        <div className="settings-assistant__head">
          <div className="assistant__logo" aria-hidden="true">
            <AiStarsIcon />
          </div>
          <p>Озвучу голосом или введи настройки сам</p>
        </div>

        <button
          className={`assistant__voice${recording ? " is-recording" : ""}`}
          type="button"
          disabled={!micAvailable && !recording}
          aria-pressed={recording}
          aria-label={recording ? "Остановить запись" : "Сказать настройки голосом"}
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
      </div>
    </div>
  );
}
