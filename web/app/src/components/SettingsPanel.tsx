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
  onClose: () => void;
  onApply: (settings: DriverSettingsView) => void;
  recording: boolean;
  micAvailable: boolean;
  micError?: string;
  serverError?: string;
  transcript?: TranscriptMessage;
  onMicStart: () => void;
  onMicStop: () => void;
  alwaysListen: boolean;
  onAlwaysListenChange: (value: boolean) => void;
};

type Form = {
  minPrice: number;
  earnings: number;
  distanceKm: number;
  pickupMin: number;
  rating: number;
  goal: number;
  voiceEnabled: boolean;
  disablePersonalSettings: boolean;
};

const DEFAULTS: Form = {
  minPrice: 200,
  earnings: 600,
  distanceKm: 0,
  pickupMin: 0,
  rating: 4.8,
  goal: 0,
  voiceEnabled: true,
  disablePersonalSettings: false,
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
      voiceEnabled: settings?.voiceEnabled ?? DEFAULTS.voiceEnabled,
      disablePersonalSettings:
        settings?.disablePersonalSettings ?? DEFAULTS.disablePersonalSettings,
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
    voiceEnabled: value.voiceEnabled,
    disablePersonalSettings: value.disablePersonalSettings,
  };
}

function pickupMinutesToMeters(minutes: number) {
  return Math.max(0, Math.round((minutes * 60 - 128.84) / 0.143495));
}

export function SettingsPanel({
  settings,
  onClose,
  onApply,
  recording,
  micAvailable,
  micError,
  serverError,
  transcript,
  onMicStart,
  onMicStop,
  alwaysListen,
  onAlwaysListenChange,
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
      voiceEnabled: form.voiceEnabled,
      disablePersonalSettings: form.disablePersonalSettings,
    });
    dirty.current = false;
  }

  function toggleVoice() {
    dirty.current = true;
    setForm((current) => ({ ...current, voiceEnabled: !current.voiceEnabled }));
  }

  function toggleStandard() {
    dirty.current = true;
    setForm((current) => ({
      ...current,
      disablePersonalSettings: !current.disablePersonalSettings,
    }));
  }

  function confirm() {
    commit();
    onClose();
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
            className={`switch${form.voiceEnabled ? " is-on" : ""}`}
            type="button"
            aria-pressed={form.voiceEnabled}
            aria-label="Голосовой ИИ-ассистент"
            onClick={toggleVoice}
          >
            <span className="switch__knob" />
          </button>
        </div>

        <div className="settings-row">
          <MicIcon className="settings-row__icon" />
          <span className="settings-row__label">Слушать постоянно</span>
          <button
            className={`switch${alwaysListen ? " is-on" : ""}`}
            type="button"
            aria-pressed={alwaysListen}
            aria-label="Слушать постоянно"
            onClick={() => onAlwaysListenChange(!alwaysListen)}
          >
            <span className="switch__knob" />
          </button>
        </div>
        {alwaysListen && (
          <p className="settings-hint">
            Микрофон слушает всё время. Выключите, если вокруг шумно.
          </p>
        )}

        <div className="settings-row">
          <span className="settings-row__ruble">ƒ</span>
          <span className="settings-row__label">Стандартная формула</span>
          <button
            className={`switch${form.disablePersonalSettings ? " is-on" : ""}`}
            type="button"
            aria-pressed={form.disablePersonalSettings}
            aria-label="Использовать стандартную формулу"
            onClick={toggleStandard}
          >
            <span className="switch__knob" />
          </button>
        </div>

        {form.disablePersonalSettings && (
          <p className="settings-hint">
            Цена ≥ рекомендованной, rate ≥ p40. Личные фильтры не применяются.
          </p>
        )}

        <label className={`settings-row${form.disablePersonalSettings ? " is-disabled" : ""}`}>
          <span className="settings-row__ruble">₽</span>
          <span className="settings-row__label">Минимальная цена</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            step="10"
            value={form.minPrice}
            disabled={form.disablePersonalSettings}
            onChange={(event) => update("minPrice", event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>

        <label className={`settings-row${form.disablePersonalSettings ? " is-disabled" : ""}`}>
          <IncomeIcon className="settings-row__icon" />
          <span className="settings-row__label">Желаемый заработок в час</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            step="50"
            value={form.earnings}
            disabled={form.disablePersonalSettings}
            onChange={(event) => update("earnings", event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.currentTarget.blur();
              }
            }}
          />
        </label>

        <label className={`settings-row${form.disablePersonalSettings ? " is-disabled" : ""}`}>
          <RouteIcon className="settings-row__icon" />
          <span className="settings-row__label">Максимальная дистанция</span>
          <span className="settings-row__unit">
            <input
              className="settings-input"
              type="number"
              min="0"
              step="0.5"
              value={form.distanceKm === 0 ? "" : form.distanceKm}
              placeholder="без ограничения"
              disabled={form.disablePersonalSettings}
              onChange={(event) => update("distanceKm", event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.currentTarget.blur();
                }
              }}
            />
            <span>КМ</span>
          </span>
        </label>

        <label className={`settings-row${form.disablePersonalSettings ? " is-disabled" : ""}`}>
          <ClockIcon className="settings-row__icon" />
          <span className="settings-row__label">Время подачи</span>
          <span className="settings-row__unit">
            <input
              className="settings-input"
              type="number"
              min="0"
              step="1"
              value={form.pickupMin === 0 ? "" : form.pickupMin}
              placeholder="без ограничения"
              disabled={form.disablePersonalSettings}
              onChange={(event) => update("pickupMin", event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.currentTarget.blur();
                }
              }}
            />
            <span>МИН</span>
          </span>
        </label>

        <label className={`settings-row${form.disablePersonalSettings ? " is-disabled" : ""}`}>
          <StarIcon className="settings-row__icon" />
          <span className="settings-row__label">Минимальный рейтинг пассажира</span>
          <input
            className="settings-input"
            type="number"
            min="0"
            max="5"
            step="0.1"
            value={form.rating}
            disabled={form.disablePersonalSettings}
            onChange={(event) => update("rating", event.target.value)}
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

        <button className="btn btn--primary settings-confirm" type="button" onClick={confirm}>
          Подтвердить
        </button>
      </div>
    </div>
  );
}
