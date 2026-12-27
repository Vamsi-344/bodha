"use client";

import dynamic from "next/dynamic";
import { useEffect, useRef, useState } from "react";
import "@xterm/xterm/css/xterm.css";

const Editor = dynamic(
  async () => {
    const [wrapper, monaco] = await Promise.all([
      import("@monaco-editor/react"),
      import("monaco-editor/editor/editor.api"),
    ]);
    await import("monaco-editor/languages/definitions/python/register");
    (self as typeof globalThis & { MonacoEnvironment?: { getWorker: () => Worker } }).MonacoEnvironment = {
      getWorker: () => new Worker(new URL("./monaco-worker.ts", import.meta.url)),
    };
    wrapper.loader.config({ monaco });
    return wrapper.default;
  },
  { ssr: false, loading: () => <p>Loading editor…</p> },
);

type Lab = { id: string; state: string; generation: number; pathId: string; challengeId: string };
type FileData = { path: string; content: string; revision: string };
type ApiError = Error & { status?: number };

function readSession(key: string): string | null {
  try { return sessionStorage.getItem(key); } catch { return null; }
}
function writeSession(key: string, value: string | null) {
  try { if (value === null) sessionStorage.removeItem(key); else sessionStorage.setItem(key, value); } catch { /* Storage is optional. */ }
}

async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  const timeout = AbortSignal.timeout(15000);
  const response = await fetch(`/api/v1${path}`, {
    ...options,
    signal: options.signal ? AbortSignal.any([options.signal, timeout]) : timeout,
    headers: {
      ...(options.body ? { "Content-Type": "application/json" } : {}),
      ...options.headers,
    },
  });
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    const error: ApiError = new Error(
      data?.error?.message || "The lab could not be reached. Try again.",
    );
    error.status = response.status;
    throw error;
  }
  return response.json() as Promise<T>;
}

function TerminalPane({ lab, csrf }: { lab: Lab; csrf: string }) {
  const element = useRef<HTMLDivElement>(null);
  const [status, setStatus] = useState("Connecting terminal…");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let active = true;
    let socket: WebSocket | undefined;
    let terminal: import("@xterm/xterm").Terminal | undefined;
    let observer: ResizeObserver | undefined;
    let ping: ReturnType<typeof setInterval> | undefined;
    const abort = new AbortController();
    async function connect() {
      try {
        const [{ Terminal }, { FitAddon }] = await Promise.all([
          import("@xterm/xterm"),
          import("@xterm/addon-fit"),
        ]);
        if (!active || !element.current) return;
        terminal = new Terminal({
          cursorBlink: false,
          scrollback: 1000,
          fontSize: 13,
          theme: { background: "#202a23", foreground: "#edf1e9" },
        });
        terminal.parser.registerOscHandler(8, () => true);
        terminal.parser.registerOscHandler(52, () => true);
        const fit = new FitAddon();
        terminal.loadAddon(fit);
        terminal.open(element.current);
        fit.fit();
        const { ticket } = await api<{ ticket: string }>(
          `/labs/${encodeURIComponent(lab.id)}/terminal-ticket`,
          { method: "POST", headers: { "X-CSRF-Token": csrf }, signal: abort.signal },
        );
        if (!active) return;
        const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
        socket = new WebSocket(`${scheme}//${window.location.host}/api/v1/labs/${encodeURIComponent(lab.id)}/terminal`);
        const send = (message: object) => {
          if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(message));
        };
        socket.onopen = () => send({ type: "ticket", ticket });
        socket.onmessage = (event) => {
          try {
            const message = JSON.parse(String(event.data));
            if (message.type === "status" && message.state === "ready") {
              setStatus("Terminal connected");
              fit.fit();
              send({ type: "resize", rows: terminal?.rows, cols: terminal?.cols });
            } else if (message.type === "output" && typeof message.data === "string") {
              terminal?.write(message.data);
            } else if (message.type === "error") setStatus("Terminal unavailable");
          } catch {
            socket?.close();
            setStatus("Terminal response was invalid");
          }
        };
        socket.onclose = () => { if (active) setStatus("Terminal disconnected"); };
        socket.onerror = () => { if (active) setStatus("Terminal unavailable"); };
        terminal.onData((data) => {
          const characters = Array.from(data);
          for (let i = 0; i < characters.length; i += 1000) {
            send({ type: "input", data: characters.slice(i, i + 1000).join("") });
          }
        });
        terminal.onResize(({ rows, cols }) => send({ type: "resize", rows, cols }));
        observer = new ResizeObserver(() => { if (active) fit.fit(); });
        observer.observe(element.current);
        ping = setInterval(() => send({ type: "ping" }), 25000);
      } catch {
        if (active) setStatus("Terminal unavailable. Reopen the lab to retry.");
      }
    }
    void connect();
    return () => {
      active = false;
      abort.abort();
      if (ping) clearInterval(ping);
      observer?.disconnect();
      socket?.close();
      terminal?.dispose();
    };
  }, [lab.id, lab.generation, csrf, attempt]);
  return <section className="practice-terminal"><div className="practice-bar"><h3>Terminal</h3><span aria-live="polite">{status}</span>{status !== "Connecting terminal…" && status !== "Terminal connected" ? <button type="button" onClick={() => { setStatus("Connecting terminal…"); setAttempt((value) => value + 1); }}>Reconnect</button> : null}</div><div ref={element} className="terminal-screen" aria-label="Lab terminal" /></section>;
}

export default function LabPanel({ pathId, challengeId }: { pathId: string; challengeId: string }) {
  const [lab, setLab] = useState<Lab | null>(null);
  const [csrf, setCsrf] = useState("");
  const [file, setFile] = useState<FileData | null>(null);
  const [content, setContent] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [restoring, setRestoring] = useState(true);
  const [saving, setSaving] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [fileGeneration, setFileGeneration] = useState<number | null>(null);
  const polls = useRef(0);
  const key = useRef<string | null>(null);
  const lastEditorActivity = useRef(0);
  const supported = challengeId === "dsa-binary-search";
  const ready = lab?.state === "READY";
  const labId = lab?.id;
  const generation = lab?.generation;
  const storageKey = `bodha:lab:${pathId}:${challengeId}`;

  function edit(value: string) {
    setContent(value);
    if (!lab || Date.now() - lastEditorActivity.current < 30000) return;
    lastEditorActivity.current = Date.now();
    void api(`/labs/${encodeURIComponent(lab.id)}/activity`, {
      method: "POST", headers: { "X-CSRF-Token": csrf }, body: "{}",
    }).catch(() => setMessage("Could not refresh lab activity. Save your work and reconnect."));
  }

  useEffect(() => {
    const controller = new AbortController();
    async function restore() {
      const id = readSession(storageKey);
      if (!id) return;
      try {
        const [user, existing] = await Promise.all([
          api<{ csrfToken: string }>("/me", { signal: controller.signal }),
          api<Lab>(`/labs/${encodeURIComponent(id)}`, { signal: controller.signal }),
        ]);
        if (existing.pathId !== pathId || existing.challengeId !== challengeId) {
          writeSession(storageKey, null);
          return;
        }
        setCsrf(user.csrfToken);
        setLab(existing);
      } catch (error) {
        if (controller.signal.aborted) return;
        if ((error as ApiError)?.status === 401 || (error as ApiError)?.status === 404) writeSession(storageKey, null);
        else setMessage("Could not restore the lab. Reopen this lesson to retry.");
      }
    }
    void restore().finally(() => { if (!controller.signal.aborted) setRestoring(false); });
    return () => controller.abort();
  }, [storageKey, pathId, challengeId]);

  async function start() {
    setBusy(true);
    setMessage("");
    polls.current = 0;
    try {
      const user = await api<{ csrfToken: string }>("/me");
      setCsrf(user.csrfToken);
      key.current ??= readSession(`${storageKey}:request`) ?? crypto.randomUUID();
      writeSession(`${storageKey}:request`, key.current);
      const next = await api<Lab>("/labs", {
        method: "POST",
        headers: { "X-CSRF-Token": user.csrfToken, "Idempotency-Key": key.current },
        body: JSON.stringify({ pathId, challengeId, challengeVersion: 1 }),
      });
      setLab(next);
      writeSession(storageKey, next.id);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not start the lab.");
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    if (!lab || !["QUEUED", "PROVISIONING", "RESETTING", "STOPPING"].includes(lab.state)) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      if (++polls.current > 90) {
        setMessage("The lab is taking longer than expected. Reopen this lesson to retry.");
        return;
      }
      try {
        const next = await api<Lab>(`/labs/${encodeURIComponent(lab.id)}`, { signal: controller.signal });
        setLab(next);
      } catch {
        if (!controller.signal.aborted) setMessage("Could not check the lab. Reopen this lesson to retry.");
      }
    }, 1500);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [lab]);

  useEffect(() => {
    if (!ready || !labId || generation === undefined) return;
    const controller = new AbortController();
    api<FileData>(`/labs/${encodeURIComponent(labId)}/files/solution.py`, { signal: controller.signal })
      .then((next) => { setFile(next); setContent(next.content); setFileGeneration(generation); setConflict(false); })
      .catch(() => { if (!controller.signal.aborted) setMessage("Could not load the exercise file."); });
    return () => controller.abort();
  }, [labId, generation, ready]);

  useEffect(() => {
    if (!ready || !labId) return;
    const id = labId;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function check() {
      try {
        const next = await api<Lab>(`/labs/${encodeURIComponent(id)}`, { signal: controller.signal });
        if (controller.signal.aborted) return;
        setLab((current) => current?.id === id && current.state === "READY" && current.generation === generation ? next : current);
      } catch {
        // A transport failure cannot tell us whether the lab has expired.
      }
      if (!controller.signal.aborted) timer = setTimeout(check, 5000);
    }
    timer = setTimeout(check, 5000);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [ready, labId, generation]);

  async function save() {
    if (!lab || !file) return;
    const submitted = content;
    setSaving(true);
    setMessage("");
    setConflict(false);
    try {
      const next = await api<FileData>(`/labs/${encodeURIComponent(lab.id)}/files/solution.py`, {
        method: "PUT",
        headers: { "X-CSRF-Token": csrf },
        body: JSON.stringify({ content: submitted, revision: file.revision }),
      });
      setFile(next);
      setMessage("Saved.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not save the file.");
      if ((error as ApiError)?.status === 409) setConflict(true);
    } finally {
      setSaving(false);
    }
  }

  async function reloadFile() {
    if (!lab || !file || (content !== file.content && !window.confirm("Reload the file and discard your unsaved changes?"))) return;
    setSaving(true);
    try {
      const next = await api<FileData>(`/labs/${encodeURIComponent(lab.id)}/files/solution.py`);
      setFile(next);
      setContent(next.content);
      setConflict(false);
      setMessage("File reloaded.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not reload the file.");
    } finally {
      setSaving(false);
    }
  }

  async function changeLab(action: "reset" | "stop") {
    if (!lab || !window.confirm(action === "reset" ? "Reset the lab and discard its files?" : "Stop the lab and discard its files?")) return;
    setBusy(true);
    setMessage("");
    try {
      const next = await api<Lab>(`/labs/${encodeURIComponent(lab.id)}/${action}`, {
        method: "POST",
        headers: { "X-CSRF-Token": csrf },
        body: "{}",
      });
      polls.current = 0;
      setLab(next);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not update the lab.");
    } finally {
      setBusy(false);
    }
  }

  async function retryStatus() {
    if (!lab) return;
    setBusy(true);
    try {
      const next = await api<Lab>(`/labs/${encodeURIComponent(lab.id)}`);
      polls.current = 0;
      setMessage("");
      setLab(next);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not check the lab.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <aside className={`workspace-lab${ready ? " practice-live" : ""}`} aria-label="Practice lab">
      <h2>Practice</h2>
      {!supported && <p>Practice is not available for this lesson yet.</p>}
      {supported && !lab && <><p>Start an isolated lab to edit and run your solution.</p><button className="primary" type="button" disabled={busy || restoring} onClick={start}>{restoring ? "Checking…" : busy ? "Starting…" : "Start lab"}</button></>}
      {lab && !ready && <p aria-live="polite">{["QUEUED", "PROVISIONING", "RESETTING", "STOPPING"].includes(lab.state) ? "Preparing your lab…" : `Lab ${lab.state.toLowerCase()}.`}</p>}
      {lab && !ready && message && ["QUEUED", "PROVISIONING", "RESETTING", "STOPPING"].includes(lab.state) && <button type="button" disabled={busy} onClick={retryStatus}>Retry status</button>}
      {lab && ["STOPPED", "EXPIRED", "FAILED"].includes(lab.state) && <button type="button" className="primary" onClick={() => { writeSession(storageKey, null); writeSession(`${storageKey}:request`, null); key.current = null; setLab(null); setFile(null); setMessage(""); }}>Start another lab</button>}
      {lab && ready && <div className="practice-actions"><button type="button" disabled={busy} onClick={() => changeLab("reset")}>Reset lab</button><button type="button" disabled={busy} onClick={() => changeLab("stop")}>Stop lab</button></div>}
      {ready && file && fileGeneration === lab?.generation && <section className="practice-editor"><div className="practice-bar"><h3>solution.py</h3><div>{conflict && <button type="button" disabled={saving} onClick={reloadFile}>Reload</button>} <button type="button" disabled={saving || content === file.content} onClick={save}>{saving ? "Saving…" : "Save"}</button></div></div><Editor height="280px" language="python" value={content} onChange={(value) => edit(value ?? "")} options={{ minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false, automaticLayout: true }} /></section>}
      {ready && csrf && lab && <TerminalPane lab={lab} csrf={csrf} />}
      {message && <p className="practice-message" role="status">{message}</p>}
    </aside>
  );
}
