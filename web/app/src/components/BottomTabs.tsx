import { useState } from "react";
import { IncomeIcon, ListIcon, StarOutlineIcon, WalletIcon } from "./Icons";

const tabs = [
  { id: "feed", label: "Лента заказов", icon: ListIcon },
  { id: "income", label: "Доходы", icon: IncomeIcon },
  { id: "priority", label: "Приоритет", icon: StarOutlineIcon },
  { id: "payment", label: "Оплата", icon: WalletIcon },
];

export function BottomTabs() {
  const [active, setActive] = useState("feed");

  return (
    <nav className="tabs" aria-label="Разделы приложения">
      {tabs.map((tab) => {
        const Icon = tab.icon;
        return (
          <button
            key={tab.id}
            className={`tab${active === tab.id ? " is-active" : ""}`}
            type="button"
            aria-current={active === tab.id ? "page" : undefined}
            onClick={() => setActive(tab.id)}
          >
            <Icon />
            <span>{tab.label}</span>
          </button>
        );
      })}
    </nav>
  );
}
