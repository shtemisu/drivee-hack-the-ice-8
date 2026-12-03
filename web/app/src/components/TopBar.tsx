import { MenuIcon, SettingsIcon } from "./Icons";

type Props = {
  available: boolean;
  logsOpen: boolean;
  onToggle: () => void;
  onSettings: () => void;
  onLogs: () => void;
};

export function TopBar({ available, logsOpen, onToggle, onSettings, onLogs }: Props) {
  return (
    <header className="topbar">
      <button
        className={`icon-btn${logsOpen ? " is-active" : ""}`}
        type="button"
        aria-label="Логи смены"
        title="Логи смены"
        aria-pressed={logsOpen}
        onClick={onLogs}
      >
        <MenuIcon />
      </button>

      <button
        className={`status${available ? "" : " is-busy"}`}
        type="button"
        aria-pressed={available}
        aria-label="Статус водителя"
        onClick={onToggle}
      >
        <span className="status__pill">
          <span className="status__label">{available ? "Свободен" : "Занят"}</span>
        </span>
      </button>

      <button className="icon-btn" type="button" aria-label="Настройки" onClick={onSettings}>
        <SettingsIcon />
      </button>
    </header>
  );
}
