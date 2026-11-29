import { useEffect, useState } from "react";
import { postJSON, requestJSON } from "./api";

type Device = {
  registration: ServiceWorkerRegistration;
  subscription: PushSubscription | null;
  publicKey: string;
  enabled: boolean;
};

function applicationKey(publicKey: string) {
  const bytes = atob(publicKey.replace(/-/g, "+").replace(/_/g, "/"));
  return Uint8Array.from(bytes, value => value.charCodeAt(0));
}

export function TurnAlerts({ roomID }: { roomID?: string }) {
  const [device, setDevice] = useState<Device | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [refresh, setRefresh] = useState(0);
  const supported = window.isSecureContext && "serviceWorker" in navigator &&
    "PushManager" in window && "Notification" in window;

  useEffect(() => {
    if (!supported) return;
    let current = true;
    async function read() {
      const [{ publicKey }, existing] = await Promise.all([
        requestJSON<{ publicKey: string }>("/api/turn-alerts/config"),
        navigator.serviceWorker.getRegistration("/"),
      ]);
      if (!publicKey && !existing) return;
      if (!existing && !roomID) return;
      await navigator.serviceWorker.register("/sw.js", { scope: "/" });
      const registration = await navigator.serviceWorker.ready;
      const subscription = await registration.pushManager.getSubscription();
      const enabled = subscription && (await postJSON<{ enabled: boolean }>("/api/turn-alerts/status", { endpoint: subscription.endpoint })).enabled;
      if (current) setDevice({ registration, subscription, publicKey, enabled: Boolean(enabled) });
    }
    read().catch(() => { if (current) setMessage("Couldn’t check turn alerts. Please try again."); });
    return () => { current = false; };
  }, [supported, refresh, roomID]);

  async function enable() {
    if (!device || !roomID) return;
    setBusy(true);
    setMessage("");
    try {
      // iOS requires the permission request to start within this button gesture.
      const permission = await Notification.requestPermission();
      if (permission !== "granted") {
        setMessage(permission === "denied" ? "Notifications are blocked. You can allow them in device settings." : "Turn alerts are off.");
        return;
      }
      if (device.subscription) await device.subscription.unsubscribe();
      const subscription = await device.registration.pushManager.subscribe({
        userVisibleOnly: true, applicationServerKey: applicationKey(device.publicKey),
      });
      setDevice({ ...device, subscription, enabled: false });
      const { endpoint, keys } = subscription.toJSON();
      await postJSON(`/api/rooms/${roomID}/turn-alerts`, { endpoint, keys });
      setDevice({ ...device, subscription, enabled: true });
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Couldn’t enable turn alerts. Please try again.");
    } finally { setBusy(false); }
  }

  async function disable() {
    if (!device?.subscription) return;
    setBusy(true);
    setMessage("");
    try {
      await postJSON("/api/turn-alerts/unsubscribe", { endpoint: device.subscription.endpoint });
      await device.subscription.unsubscribe();
      setDevice({ ...device, subscription: null, enabled: false });
    } catch {
      setMessage("Couldn’t finish turning off alerts. Please try again.");
    } finally { setBusy(false); }
  }

  if (!supported) return roomID ? <p className="hint">For iPhone turn alerts, open the game from your Home Screen on iOS 16.4 or later.</p> : null;
  if (!device && message) return <p role="status">{message} <button type="button" className="text-button" onClick={() => {
    setMessage(""); setRefresh(value => value + 1);
  }}>Retry</button></p>;
  if (!device || (!device.subscription && !(roomID && device.publicKey))) return null;
  return <section aria-label="Turn alerts">
    <p className="hint">{device.enabled ? "Turn alerts are on for this guest’s games on this device." : "Turn alerts are off. Get a notification when a human opponent passes play to you."}</p>
    {roomID && device.publicKey && !device.enabled && <button type="button" className="secondary" disabled={busy} onClick={enable}>Enable turn alerts</button>}
    {device.subscription && <button type="button" className="secondary" disabled={busy} onClick={disable}>Turn off turn alerts</button>}
    {message && <p role="status">{message}</p>}
  </section>;
}
