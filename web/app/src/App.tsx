import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AssistantPanel } from "./components/AssistantPanel";
import { BottomTabs } from "./components/BottomTabs";
import { Onboarding } from "./components/Onboarding";
import { OrderCard } from "./components/OrderCard";
import { SettingsPanel } from "./components/SettingsPanel";
import { TopBar } from "./components/TopBar";
import { buildVisibleOrders } from "./data/orders";
import { useAssistantSocket } from "./hooks/useAssistantSocket";
import { useMicrophone } from "./hooks/useMicrophone";
import { useShiftSimulation } from "./hooks/useShiftSimulation";
import type { AssistantAction, DriverSettingsView, TimelineEvent } from "./types";

const DEFAULT_SETTINGS: DriverSettingsView = {
  minPrice: 300,
  desiredEarningsPerHour: 600,
  maxOrderDistanceM: 5000,
  maxPickupM: 1200,
  ignoreZones: [],
  priorityZones: [],
  minPassengerRating: 4.8,
  dailyEarningsGoal: 0,
};

function withGoal(settings: DriverSettingsView | undefined, goal: number): DriverSettingsView {
  const empty =
    !settings ||
    (settings.minPrice === 0 &&
      settings.desiredEarningsPerHour === 0 &&
      settings.maxOrderDistanceM === 0 &&
      settings.maxPickupM === 0);
  const base = empty ? DEFAULT_SETTINGS : (settings as DriverSettingsView);
  return {
    ...base,
    ignoreZones: base.ignoreZones ?? [],
    priorityZones: base.priorityZones ?? [],
    dailyEarningsGoal: goal,
  };
}

function defaultSpeed() {
  const value = Number(new URLSearchParams(window.location.search).get("speed"));
  return Number.isFinite(value) && value > 0 ? value : 4;
}

function defaultMode(): "speech" | "decision" {
  return new URLSearchParams(window.location.search).get("mode") === "decision"
    ? "decision"
    : "speech";
}

export default function App() {
  const [available, setAvailable] = useState(true);
  const [selectedId, setSelectedId] = useState("");
  const [bestOrderId, setBestOrderId] = useState<number | null>(null);
  const [bestBid, setBestBid] = useState(0);
  const [action, setAction] = useState<AssistantAction>("idle");
  const [speed] = useState(defaultSpeed);
  const [mode] = useState(defaultMode);
  const [setupStep, setSetupStep] = useState<"greeting" | "goal" | null>("greeting");
  const [showSettings, setShowSettings] = useState(false);
  const [goalDraft, setGoalDraft] = useState(10000);

  const sendEventRef = useRef<(event: TimelineEvent) => void>(() => {});

  // Смену загружаем сразу, но проигрывание стартует только после
  // session.ready: иначе за время загрузки CSV (несколько секунд)
  // в WebSocket уедет пачка устаревших событий.
  const playback = useShiftSimulation({
    speed,
    autoPlay: false,
    onEvent: (event) => sendEventRef.current(event),
  });
  const assistant = useAssistantSocket(playback.simulation, mode);
  const microphone = useMicrophone((audioBase64, sampleRate) => {
    assistant.sendAudio(audioBase64, sampleRate);
  });

  useEffect(() => {
    sendEventRef.current = assistant.sendEvent;
  }, [assistant.sendEvent]);

  useEffect(() => {
    if (assistant.connection === "open" && setupStep === null && !showSettings) {
      playback.resume();
    } else {
      playback.pause();
    }
  }, [assistant.connection, setupStep, showSettings, playback.pause, playback.resume]);

  useEffect(() => {
    const goal = assistant.settings?.dailyEarningsGoal;
    if (setupStep === "goal" && goal && goal > 0) {
      setGoalDraft(goal);
    }
  }, [setupStep, assistant.settings?.dailyEarningsGoal]);

  useEffect(() => {
    const phrase = assistant.phrase;
    if (!phrase) {
      return;
    }

    if ((phrase.action === "recommend" || phrase.action === "bid") && phrase.orderId) {
      setBestOrderId(phrase.orderId);
      setBestBid(phrase.bid > 0 ? phrase.bid : 0);
      setAction("idle");
    }

    // Даём водителю время прочитать и нажать кнопку.
    if (phrase.action === "recommend" || phrase.action === "bid") {
      playback.pause();
    } else if (phrase.action === "info") {
      // Даём прочитать ответ на команду, потом продолжаем ленту.
      const timer = window.setTimeout(() => playback.resume(), 3000);
      return () => window.clearTimeout(timer);
    }
  }, [assistant.phrase, playback.pause, playback.resume]);

  useEffect(() => {
    if (!assistant.error) {
      return;
    }
    const timer = window.setTimeout(() => playback.resume(), 2000);
    return () => window.clearTimeout(timer);
  }, [assistant.error, playback.resume]);

  const orders = useMemo(
    () =>
      playback.simulation
        ? buildVisibleOrders(playback.simulation, playback.feed, bestOrderId, bestBid)
        : [],
    [playback.simulation, playback.feed, bestOrderId, bestBid],
  );

  const bestOrder = orders.find((order) => order.id === String(bestOrderId));
  const selectedOrder = orders.find((order) => order.id === selectedId);
  const actionOrder = bestOrder;
  const panelOrder = actionOrder ?? selectedOrder;

  useEffect(() => {
    if (bestOrderId !== null) {
      setSelectedId(String(bestOrderId));
    }
  }, [bestOrderId]);

  useEffect(() => {
    if (orders.length === 0) {
      if (selectedId !== "") {
        setSelectedId("");
      }
      return;
    }
    if (!orders.some((order) => order.id === selectedId)) {
      setSelectedId(orders[0].id);
    }
  }, [orders, selectedId]);

  const handleOffer = useCallback(() => {
    if (!actionOrder || assistant.connection !== "open" || action !== "idle") {
      return;
    }
    assistant.sendCommand(`ставь ${actionOrder.suggest}`);
    setAction("sent");
  }, [actionOrder, assistant, action]);

  const handleSkip = useCallback(() => {
    if (assistant.connection !== "open" || action !== "idle") {
      return;
    }
    assistant.sendCommand("пропусти");
    setAction("skipped");
  }, [assistant, action]);

  const handleMicStart = useCallback(() => {
    assistant.stopAudio();
    playback.pause();
    void microphone.start();
  }, [assistant, microphone.start, playback.pause]);

  const handleMicStop = useCallback(() => {
    microphone.stop();
  }, [microphone.stop]);

  const closeSettings = useCallback(() => {
    setShowSettings(false);
    if (setupStep === "greeting") {
      setSetupStep("goal");
    }
  }, [setupStep]);

  const finishSetup = useCallback(
    (goal: number) => {
      assistant.updateSettings(withGoal(assistant.settings, goal));
      setSetupStep(null);
    },
    [assistant],
  );

  return (
    <main className="app">
      <TopBar
        available={available}
        onToggle={() => setAvailable((value) => !value)}
        onSettings={() => setShowSettings(true)}
      />

      <section className="orders" aria-label="Лента заказов">
        {playback.status === "loading" && <p className="feed-note">Загружаем смену…</p>}

        {playback.status === "error" && (
          <p className="feed-note">
            Не удалось загрузить смену: {playback.error}
          </p>
        )}

        {orders.map((order) => (
          <OrderCard
            key={order.id}
            order={order}
            selected={order.id === selectedId}
            onSelect={() => setSelectedId(order.id)}
          />
        ))}

        {playback.status !== "loading" &&
          playback.status !== "paused" &&
          playback.status !== "error" &&
          orders.length === 0 && <p className="feed-note">Лента пока пуста</p>}
      </section>

      <AssistantPanel
        order={panelOrder}
        phrase={assistant.phrase}
        transcript={assistant.transcript}
        action={action}
        canAct={assistant.connection === "open" && Boolean(actionOrder)}
        connection={assistant.connection}
        recording={microphone.status === "recording"}
        micAvailable={assistant.connection === "open"}
        micError={microphone.error}
        serverError={assistant.error}
        onMicStart={handleMicStart}
        onMicStop={handleMicStop}
        onOffer={handleOffer}
        onSkip={handleSkip}
      />

      <BottomTabs />

      {setupStep && !showSettings && (
        <Onboarding
          step={setupStep}
          goal={goalDraft}
          onGoalChange={setGoalDraft}
          onOpenSettings={() => setShowSettings(true)}
          onSkip={() => setSetupStep("goal")}
          onSetGoal={() => finishSetup(goalDraft)}
          onNoGoal={() => finishSetup(0)}
          recording={microphone.status === "recording"}
          micAvailable={assistant.connection === "open"}
          micError={microphone.error}
          serverError={assistant.error}
          transcript={assistant.transcript}
          onMicStart={handleMicStart}
          onMicStop={handleMicStop}
        />
      )}

      {showSettings && (
        <SettingsPanel
          settings={assistant.settings}
          quiet={assistant.state?.quiet ?? false}
          onClose={closeSettings}
          onApply={assistant.updateSettings}
          onVoiceToggle={(enabled) => assistant.sendCommand(enabled ? "говори" : "тихо")}
          recording={microphone.status === "recording"}
          micAvailable={assistant.connection === "open"}
          micError={microphone.error}
          serverError={assistant.error}
          transcript={assistant.transcript}
          onMicStart={handleMicStart}
          onMicStop={handleMicStop}
        />
      )}
    </main>
  );
}
