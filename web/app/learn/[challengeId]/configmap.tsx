"use client";

import { FormEvent, useState } from "react";

const starter = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: app-config\ndata: {}\n";

export default function ConfigMapPractice({ pathId }: { pathId: string }) {
  const [manifest, setManifest] = useState(starter);
  const [result, setResult] = useState("");
  const [checking, setChecking] = useState(false);

  async function check(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setChecking(true);
    setResult("");
    try {
      const session = await fetch("/api/v1/me", { signal: AbortSignal.timeout(10000) });
      if (!session.ok) throw new Error("Sign in to check your manifest.");
      const { csrfToken } = await session.json();
      const response = await fetch(`/api/v1/paths/${encodeURIComponent(pathId)}/lessons/k8s-configmap/check`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
        body: JSON.stringify({ manifest }),
        signal: AbortSignal.timeout(10000),
      });
      const body = await response.json();
      setResult(body.message ?? body.error?.message ?? "Could not check the manifest.");
    } catch (error) {
      setResult(error instanceof Error ? error.message : "Could not check the manifest.");
    } finally {
      setChecking(false);
    }
  }

  return (
    <section className="workspace-mentor" aria-label="ConfigMap practice">
      <h2>ConfigMap practice</h2>
      <p>Set <code>APP_MESSAGE</code> to <code>hello</code> in <code>app-config</code>. Check the YAML to record your progress.</p>
      <form onSubmit={check}>
        <label htmlFor="configmap-yaml">ConfigMap YAML</label>
        <textarea id="configmap-yaml" className="manifest-editor" value={manifest} spellCheck={false} onChange={(event) => setManifest(event.target.value)} maxLength={8192} required />
        <button type="submit" disabled={checking}>{checking ? "Checking…" : "Check manifest"}</button>
      </form>
      {result && <p role="status">{result}</p>}
    </section>
  );
}
