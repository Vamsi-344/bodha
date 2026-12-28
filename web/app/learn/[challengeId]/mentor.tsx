"use client";

import { FormEvent, useEffect, useState } from "react";

export default function Mentor({ pathId, challengeId }: { pathId: string; challengeId: string }) {
  const [csrf, setCsrf] = useState("");
  const [question, setQuestion] = useState("");
  const [hint, setHint] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    fetch("/api/v1/me", { signal: controller.signal })
      .then((response) => response.ok ? response.json() : Promise.reject())
      .then((user) => setCsrf(user.csrfToken))
      .catch(() => { if (!controller.signal.aborted) setError("Sign in to use the mentor."); });
    return () => controller.abort();
  }, []);

  async function ask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!csrf || busy || !question.trim()) return;
    setBusy(true);
    setError("");
    setHint("");
    try {
      const response = await fetch("/api/v1/mentor/hint", {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
        body: JSON.stringify({ pathId, challengeId, question }),
        signal: AbortSignal.timeout(40000),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result?.error?.message || "The mentor is unavailable.");
      setHint(result.hint);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The mentor is unavailable.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <section aria-label="AI mentor" className="workspace-mentor">
      <h2>Ask the mentor</h2>
      <p>Sarvam uses this lesson and your latest check results to guide its hint.</p>
      <form onSubmit={ask}>
        <label htmlFor="mentor-question">Your question</label>
        <textarea placeholder="What should I try next?" id="mentor-question" value={question} onChange={(event) => setQuestion(event.target.value)} maxLength={1200} required />
        <button type="submit" disabled={!csrf || busy}>{busy ? "Thinking…" : "Ask for a hint"}</button>
      </form>
      {error && <p role="alert">{error}</p>}
      {hint && <div aria-live="polite"><h3>Hint</h3><p style={{ whiteSpace: "pre-wrap" }}>{hint}</p></div>}
    </section>
  );
}
