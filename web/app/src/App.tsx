import { useState } from "react";
import { AssistantPanel } from "./components/AssistantPanel";
import { BottomTabs } from "./components/BottomTabs";
import { OrderCard } from "./components/OrderCard";
import { TopBar } from "./components/TopBar";
import { orders } from "./data/orders";
import type { AssistantAction } from "./types";

export default function App() {
  const [available, setAvailable] = useState(true);
  const [selectedId, setSelectedId] = useState(orders[0]?.id ?? "");
  const [action, setAction] = useState<AssistantAction>("idle");

  const selected = orders.find((order) => order.id === selectedId);

  function selectOrder(id: string) {
    setSelectedId(id);
    setAction("idle");
  }

  return (
    <main className="app">
      <TopBar available={available} onToggle={() => setAvailable((value) => !value)} />

      <section className="orders" aria-label="Лента заказов">
        {orders.map((order) => (
          <OrderCard
            key={order.id}
            order={order}
            selected={order.id === selectedId}
            onSelect={() => selectOrder(order.id)}
          />
        ))}
      </section>

      <AssistantPanel
        order={selected}
        action={action}
        onOffer={() => setAction("sent")}
        onSkip={() => setAction("skipped")}
      />

      <BottomTabs />
    </main>
  );
}
