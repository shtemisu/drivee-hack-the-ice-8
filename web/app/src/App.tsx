import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AssistantPanel } from "./components/AssistantPanel";
import { BottomTabs } from "./components/BottomTabs";
import { LogPanel } from "./components/LogPanel";
import { NotificationBanner } from "./components/NotificationBanner";
import { Onboarding } from "./components/Onboarding";
import { OrderCard } from "./components/OrderCard";
import { SettingsPanel } from "./components/SettingsPanel";
import { TopBar } from "./components/TopBar";
import { buildOrderById, buildVisibleOrders, findOfferAt } from "./data/orders";
import { useAssistantSocket } from "./hooks/useAssistantSocket";
import { useMicrophone } from "./hooks/useMicrophone";
import { useShiftSimulation } from "./hooks/useShiftSimulation";
import { playNotificationChime } from "./lib/notify";
import { wavDurationMs } from "./lib/wav";
import type {
  AssistantAction,
  DriverSettingsView,
  LogEntry,
  PhraseMessage,
  PhraseMeta,
  TimelineEvent,
} from "./types";

const DEFAULT_SETTINGS: DriverSettingsView = {
  minPrice: 200,
  desiredEarningsPerHour: 600,
  maxOrderDistanceM: 5000,
  maxPickupM: 1200,
  ignoreZones: [],
  priorityZones: [],
  minPassengerRating: 4.8,
  dailyEarningsGoal: 0,
  voiceEnabled: true,
  disablePersonalSettings: false,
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
  const [recommendation, setRecommendation] = useState<PhraseMessage>();
  const [recommendationVisible, setRecommendationVisible] = useState(false);
  // На широком экране панель логов полезна сразу, на телефоне — по кнопке.
  const [showLogs, setShowLogs] = useState(() => {
    const value = new URLSearchParams(window.location.search).get("logs");
    if (value === "1") return true;
    if (value === "0") return false;
    return window.innerWidth >= 1420;
  });
  const [logEntries, setLogEntries] = useState<LogEntry[]>([]);
  const [durations, setDurations] = useState<Record<string, number>>({});
  const [phraseMeta, setPhraseMeta] = useState<Record<string, PhraseMeta>>({});
  const pendingDriverRef = useRef<{ ts: string; durationMs: number } | null>(null);

  const sendEventRef = useRef<(event: TimelineEvent) => void>(() => {});
  const setupDoneRef = useRef(false);
  const autoListenPhraseRef = useRef<unknown>(null);
  const recommendationTimer = useRef<number | undefined>(undefined);
  const recommendationRef = useRef<PhraseMessage | undefined>(undefined);

  // Смену загружаем сразу, но проигрывание стартует только после
  // session.ready: иначе за время загрузки CSV (несколько секунд)
  // в WebSocket уедет пачка устаревших событий.
  // Пока открыт онбординг, лента уже живёт за карточкой, но события
  // в Recommendation Service не отправляем до конца настройки.
  const playback = useShiftSimulation({
    speed,
    autoPlay: false,
    onEvent: (event) => {
      if (setupDoneRef.current) {
        sendEventRef.current(event);
      }
    },
  });
  const assistant = useAssistantSocket(playback.simulation, mode, playback.offsetMs);
  const microphone = useMicrophone(
    (audioBase64, sampleRate, finishedAtMs, durationMs, auto) => {
      const ts = assistant.sendAudio(audioBase64, sampleRate, finishedAtMs, auto);
      pendingDriverRef.current = { ts, durationMs };
    },
  );
  const micAvailable = assistant.connection === "open";

  useEffect(() => {
    sendEventRef.current = assistant.sendEvent;
  }, [assistant.sendEvent]);

  useEffect(() => {
    setupDoneRef.current = setupStep === null;
  }, [setupStep]);

  useEffect(() => {
    if (assistant.connection === "open" && !showSettings) {
      playback.resume();
    } else {
      playback.pause();
    }
  }, [assistant.connection, showSettings, playback.pause, playback.resume]);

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

    const voiceEnabled = assistant.settings?.voiceEnabled ?? true;

    if ((phrase.action === "recommend" || phrase.action === "bid") && phrase.orderId) {
      if (recommendationTimer.current !== undefined) {
        window.clearTimeout(recommendationTimer.current);
        recommendationTimer.current = undefined;
      }
      recommendationRef.current = phrase;
      setRecommendation(phrase);
      setRecommendationVisible(true);
      setBestOrderId(phrase.orderId);
      setBestBid(phrase.bid > 0 ? phrase.bid : 0);
      setAction("idle");
      if (!voiceEnabled) {
        playNotificationChime();
      }
    }

    if (phrase.action === "info") {
      if (phrase.text.startsWith("Принял")) {
        setAction("accepted");
      } else if (phrase.text.startsWith("Ставлю") || phrase.text.startsWith("Ставка")) {
        setAction("sent");
      } else if (phrase.text.startsWith("Пропустил")) {
        setAction("skipped");
      } else if (
        phrase.text.startsWith("Слишком") ||
        phrase.text.startsWith("Скажи сумму") ||
        phrase.text.startsWith("Нет активного заказа")
      ) {
        // Команда не применилась — не оставляем кнопку в состоянии
        // «Ставка отправлена»/«Заказ принят».
        setAction("idle");
      }
    }

    // Даём водителю время прочитать и нажать кнопку.
    if (phrase.action === "recommend" || phrase.action === "bid") {
      playback.pause();
    } else if (phrase.action === "info") {
      // Даём прочитать ответ на команду, потом продолжаем ленту.
      const timer = window.setTimeout(() => playback.resume(), 3000);
      return () => window.clearTimeout(timer);
    }
  }, [assistant.phrase, assistant.settings?.voiceEnabled, playback.pause, playback.resume]);

  const hideRecommendation = useCallback((target: PhraseMessage) => {
    if (recommendationRef.current?.startedAt !== target.startedAt) {
      return;
    }
    setRecommendationVisible(false);
    if (recommendationTimer.current !== undefined) {
      window.clearTimeout(recommendationTimer.current);
    }
    recommendationTimer.current = window.setTimeout(() => {
      recommendationTimer.current = undefined;
      if (recommendationRef.current?.startedAt !== target.startedAt) {
        return;
      }
      recommendationRef.current = undefined;
      setRecommendation(undefined);
      setBestOrderId(null);
      setBestBid(0);
    }, 340);
  }, []);

  useEffect(() => {
    if (!assistant.error) {
      return;
    }
    const timer = window.setTimeout(() => playback.resume(), 2000);
    return () => window.clearTimeout(timer);
  }, [assistant.error, playback.resume]);

  // Длительность фразы помощника берём из WAV, который он реально
  // произнёс. Если голос выключен, аудио нет — в панели будет «—».
  useEffect(() => {
    const phrase = assistant.phrase;
    if (!phrase?.audioUrl) {
      return;
    }
    const durationMs = wavDurationMs(phrase.audioUrl);
    if (durationMs === undefined) {
      return;
    }
    const key = `assistant|${phrase.ts.replace("T", " ")}|${phrase.orderId ?? 0}`;
    setDurations((current) =>
      current[key] === durationMs ? current : { ...current, [key]: durationMs },
    );
  }, [assistant.phrase]);

  // Источник, минимальная цена и шанс выигрыша приходят только по
  // WebSocket; в CSV их нет, чтобы не ломать формат кейса.
  useEffect(() => {
    const phrase = assistant.phrase;
    if (!phrase?.orderId) {
      return;
    }
    const meta: PhraseMeta = {
      source: phrase.source,
      reservation: phrase.reservation,
      winChance: phrase.winChance,
    };
    if (!meta.source && meta.reservation === undefined && meta.winChance === undefined) {
      return;
    }
    const key = `assistant|${phrase.ts.replace("T", " ")}|${phrase.orderId}`;
    setPhraseMeta((current) => ({ ...current, [key]: meta }));
  }, [assistant.phrase]);

  // Длительность записи водителя привязываем к распознанному тексту:
  // в log.csv пара «водитель + ответ» идёт с одним ts.
  useEffect(() => {
    const transcript = assistant.transcript;
    const pending = pendingDriverRef.current;
    if (!transcript || !pending || transcript.ts !== pending.ts) {
      return;
    }
    const text = transcript.text.trim();
    if (!text) {
      pendingDriverRef.current = null;
      return;
    }
    const key = `driver|${pending.ts.replace("T", " ")}|${text}`;
    setDurations((current) => ({ ...current, [key]: pending.durationMs }));
    pendingDriverRef.current = null;
  }, [assistant.transcript]);

  // Панель логов читает хвост того же log.csv, который пишет backend.
  useEffect(() => {
    if (!showLogs) {
      return;
    }
    let cancelled = false;

    async function load() {
      try {
        const response = await fetch("/api/log?limit=500");
        if (!response.ok) {
          return;
        }
        const data = (await response.json()) as { entries?: LogEntry[] };
        if (!cancelled) {
          setLogEntries(data.entries ?? []);
        }
      } catch {
        // Следующий poll попробует снова.
      }
    }

    void load();
    const timer = window.setInterval(load, 1000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [showLogs]);

  // На выгодный заказ микрофон включается сам и ждёт ответа.
  // Если ассистент ещё говорит — сначала даём ему договорить.
  useEffect(() => {
    const phrase = assistant.phrase;
    if (!phrase || setupStep !== null || showSettings) {
      return;
    }
    if (phrase.action !== "recommend" && phrase.action !== "bid") {
      return;
    }
    // Заказ уже принят/пропущен — слушать больше нечего.
    if (action !== "idle") {
      return;
    }
    if (autoListenPhraseRef.current === phrase) {
      return;
    }
    if (!micAvailable || assistant.speaking || microphone.status === "recording") {
      return;
    }
    autoListenPhraseRef.current = phrase;
    void microphone.start(true);
  }, [
    action,
    assistant.phrase,
    assistant.speaking,
    micAvailable,
    microphone.start,
    microphone.status,
    setupStep,
    showSettings,
  ]);

  // После «бери»/«ставь»/«пропусти» микрофон не должен продолжать слушать:
  // иначе шум в салоне превращается в случайные команды.
  useEffect(() => {
    if (action !== "idle") {
      microphone.cancel();
    }
  }, [action, microphone.cancel]);

  const recommendationOffer = useMemo(() => {
    if (!recommendation?.orderId) {
      return undefined;
    }
    const live = playback.feed?.offers.find(
      (offer) => offer.orderId === recommendation.orderId,
    );
    if (live) {
      return live;
    }
    return playback.simulation
      ? findOfferAt(playback.simulation, recommendation.orderId, playback.offsetMs)
      : undefined;
  }, [playback.feed, playback.offsetMs, playback.simulation, recommendation?.orderId]);

  const recommendationOrder = useMemo(
    () =>
      recommendation?.orderId && playback.simulation
        ? buildOrderById(
            playback.simulation,
            recommendation.orderId,
            recommendation.bid,
            recommendationOffer,
          )
        : undefined,
    [playback.simulation, recommendation?.bid, recommendation?.orderId, recommendationOffer],
  );

  // Смарт-уведомление показывает один заказ поверх экрана; он может
  // отсутствовать в текущем снимке ленты, поэтому добавляем его карточку.
  const notificationOrder = useMemo(() => {
    const active = playback.notification;
    if (!active || !playback.simulation) {
      return undefined;
    }
    return buildOrderById(
      playback.simulation,
      active.orderId,
      0,
      {
        orderId: active.orderId,
        pickupM: active.pickupM,
        pickupEtaS: active.pickupEtaS,
      },
      false,
    );
  }, [playback.simulation, playback.notification]);

  // Рекомендованный заказ показываем даже если лента уже успела уехать
  // вперёд: иначе в логе рекомендация есть, а в интерфейсе карточки нет.
  const orders = useMemo(() => {
    const visible = playback.simulation
      ? buildVisibleOrders(playback.simulation, playback.feed, bestOrderId, bestBid)
      : [];

    // Рекомендованный заказ всегда поднимаем наверх: иначе он мог оказаться
    // ниже видимой области, и казалось, что выгодный заказ не появился.
    const base = recommendationOrder
      ? [
          recommendationOrder,
          ...visible.filter((order) => order.id !== recommendationOrder.id),
        ]
      : visible;

    if (notificationOrder && !base.some((order) => order.id === notificationOrder.id)) {
      return [notificationOrder, ...base];
    }
    return base;
  }, [
    playback.simulation,
    playback.feed,
    bestOrderId,
    bestBid,
    recommendationOrder,
    notificationOrder,
  ]);

  const bestOrder = orders.find((order) => order.id === String(bestOrderId));
  const selectedOrder = orders.find((order) => order.id === selectedId);

  const actionOrder = recommendationOrder ?? bestOrder;
  const panelOrder = actionOrder ?? selectedOrder;

  useEffect(() => {
    if (!recommendation || !recommendationVisible) {
      return;
    }
    const tookAction = action !== "idle";
    const noBest = bestOrderId === null;
    if (tookAction || noBest) {
      hideRecommendation(recommendation);
    }
  }, [
    action,
    bestOrderId,
    hideRecommendation,
    recommendation,
    recommendationVisible,
  ]);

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
    microphone.cancel();
    assistant.stopAudio();

    if (recommendation?.action === "bid") {
      assistant.sendCommand(`ставь ${actionOrder.suggest}`);
      setAction("sent");
    } else {
      assistant.sendCommand("бери");
      setAction("accepted");
    }
  }, [actionOrder, assistant, action, microphone.cancel, recommendation]);

  const handleNotificationSelect = useCallback(() => {
    if (playback.notification) {
      setSelectedId(String(playback.notification.orderId));
    }
  }, [playback.notification]);

  const handleNotificationAccept = useCallback(() => {
    if (
      !playback.notification ||
      bestOrderId !== playback.notification.orderId ||
      assistant.connection !== "open" ||
      action !== "idle"
    ) {
      return;
    }
    microphone.cancel();
    assistant.stopAudio();
    assistant.sendCommand("бери");
    setSelectedId(String(playback.notification.orderId));
    setAction("accepted");
  }, [action, assistant, bestOrderId, microphone.cancel, playback.notification]);

  const handleSkip = useCallback(() => {
    if (assistant.connection !== "open" || action !== "idle") {
      return;
    }
    microphone.cancel();
    assistant.stopAudio();
    assistant.sendCommand("пропусти");
    setAction("skipped");
  }, [assistant, action, microphone.cancel]);

  const handleMicStart = useCallback(() => {
    assistant.stopAudio();
    playback.pause();
    void microphone.start();
  }, [assistant, microphone.start, playback.pause]);

  const handleMicStop = useCallback(() => {
    microphone.stop();
  }, [microphone.stop]);

  const openSettings = useCallback(() => {
    microphone.cancel();
    assistant.stopAudio();
    setShowSettings(true);
  }, [microphone.cancel, assistant.stopAudio]);

  const closeSettings = useCallback(() => {
    setShowSettings(false);
    if (setupStep === "greeting") {
      setSetupStep("goal");
    }
  }, [setupStep]);

  const finishSetup = useCallback(
    (goal: number) => {
      assistant.updateSettings(withGoal(assistant.settings, goal));
      if (playback.feed) {
        assistant.sendEvent(playback.feed);
      }
      setSetupStep(null);
    },
    [assistant, playback.feed],
  );

  return (
    <div className="app-shell">
      <main className="app">
      <TopBar
        available={available}
        logsOpen={showLogs}
        onToggle={() => setAvailable((value) => !value)}
        onSettings={openSettings}
        onLogs={() => setShowLogs((value) => !value)}
      />

      <section className="orders" aria-label="Лента заказов">
        {setupStep === null && !showSettings && playback.notification && (
          <NotificationBanner
            notification={playback.notification}
            order={notificationOrder}
            offsetMs={playback.offsetMs}
            acceptEnabled={bestOrderId === playback.notification.orderId}
            onSelect={handleNotificationSelect}
            onAccept={handleNotificationAccept}
          />
        )}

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

      {setupStep === null && !showSettings && (
        <AssistantPanel
          order={panelOrder}
          phrase={assistant.phrase}
          recommendation={recommendation}
          recommendationVisible={recommendationVisible}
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
      )}

      <BottomTabs />

      {setupStep && !showSettings && (
        <Onboarding
          step={setupStep}
          goal={goalDraft}
          onGoalChange={setGoalDraft}
          onOpenSettings={openSettings}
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
          onClose={closeSettings}
          onApply={assistant.updateSettings}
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

      {!showLogs && (
        <button
          className="logs-tab"
          type="button"
          aria-label="Открыть логи"
          onClick={() => setShowLogs(true)}
        >
          <span className="logs-tab__dot" />
          Логи
        </button>
      )}

      {showLogs && (
        <LogPanel
          entries={logEntries}
          durations={durations}
          meta={phraseMeta}
          stats={assistant.stats}
          onClose={() => setShowLogs(false)}
        />
      )}
    </div>
  );
}
