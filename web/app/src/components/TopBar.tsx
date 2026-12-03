import { MenuIcon, SettingsIcon } from "./Icons";

type Props = {
  available: boolean;
  onToggle: () => void;
  onSettings: () => void;
};

export function TopBar({ available, onToggle, onSettings }: Props) {
  return (
    <header className="topbar">
      <button className="icon-btn" type="button" aria-label="Меню">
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
