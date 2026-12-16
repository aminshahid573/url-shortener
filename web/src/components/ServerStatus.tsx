import { useEffect } from "react";
import { api } from "../api/client";
import { useResource } from "../hooks/useResource";

const refreshEvery = 30_000;

export function ServerStatus() {
  const ready = useResource("readyz", (signal) => api.readiness(signal));
  const { reload } = ready;

  useEffect(() => {
    const timer = setInterval(reload, refreshEvery);
    return () => {
      clearInterval(timer);
    };
  }, [reload]);

  let state = "unknown";
  let text = "checking";
  if (ready.data) {
    const down = Object.entries(ready.data.checks)
      .filter(([, status]) => status !== "ok")
      .map(([name]) => name);
    state = down.length ? "degraded" : "ok";
    text = down.length ? `${down.join(", ")} down` : "API ok";
  } else if (ready.error !== undefined) {
    state = "down";
    text = "API unreachable";
  }

  return (
    <span
      className={`status ${state}`}
      title="Server readiness, checked every 30 seconds"
    >
      {text}
    </span>
  );
}
