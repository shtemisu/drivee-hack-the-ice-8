// Короткий звук уведомления для режима без голосового ассистента.
let context: AudioContext | null = null;

export function playNotificationChime() {
  try {
    const Ctor = window.AudioContext;
    if (!Ctor) {
      return;
    }
    context ??= new Ctor();
    if (context.state === "suspended") {
      void context.resume();
    }

    const now = context.currentTime;
    const oscillator = context.createOscillator();
    const gain = context.createGain();

    oscillator.type = "sine";
    oscillator.frequency.setValueAtTime(880, now);
    oscillator.frequency.setValueAtTime(1174.66, now + 0.12);

    gain.gain.setValueAtTime(0.0001, now);
    gain.gain.exponentialRampToValueAtTime(0.18, now + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.0001, now + 0.38);

    oscillator.connect(gain);
    gain.connect(context.destination);
    oscillator.start(now);
    oscillator.stop(now + 0.4);
  } catch {
    // Звук — необязательная часть; молча пропускаем.
  }
}
