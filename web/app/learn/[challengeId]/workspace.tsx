"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import LabPanel from "./lab-panel";
import Mentor from "./mentor";
import ConfigMapPractice from "./configmap";

type Lesson = { id: string; title: string; lesson: string; read?: boolean };
type Path = { id: string; goal: string; items: Lesson[]; pythonLab?: boolean };
type View =
  | { type: "loading" }
  | { type: "error"; message: string }
  | { type: "ready"; path: Path; index: number };

export default function Workspace({
  challengeId,
  pathId,
}: {
  challengeId: string;
  pathId: string;
}) {
  const [view, setView] = useState<View>({ type: "loading" });
  const [reading, setReading] = useState(false);
  const [readError, setReadError] = useState("");
  async function markRead() {
    setReading(true);
    setReadError("");
    try {
      const session = await fetch("/api/v1/me");
      if (!session.ok) throw new Error();
      const { csrfToken } = await session.json();
      const response = await fetch(`/api/v1/paths/${encodeURIComponent(pathId)}/lessons/${encodeURIComponent(challengeId)}/read`, {
        method: "POST", headers: { "X-CSRF-Token": csrfToken },
      });
      if (!response.ok) throw new Error();
      setView((current) => current.type === "ready" && current.path.id === pathId
        ? { ...current, path: { ...current.path, items: current.path.items.map((item) => item.id === challengeId ? { ...item, read: true } : item) } }
        : current);
    } catch {
      setReadError("Could not save your progress. Try again.");
    } finally {
      setReading(false);
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      if (!pathId) {
        setView({
          type: "error",
          message: "Open this lesson from one of your learning paths.",
        });
        return;
      }
      try {
        const response = await fetch(
          `/api/v1/paths/${encodeURIComponent(pathId)}`,
          { signal: controller.signal },
        );
        if (!response.ok) {
          setView({
            type: "error",
            message:
              response.status === 401
                ? "Sign in to open your learning path."
                : "This lesson is unavailable or is not in your learning path.",
          });
          return;
        }
        const path: Path = await response.json();
        const index = path.items.findIndex((item) => item.id === challengeId);
        if (index < 0) {
          setView({
            type: "error",
            message: "This lesson is not in your learning path.",
          });
          return;
        }
        setView({ type: "ready", path, index });
      } catch {
        if (!controller.signal.aborted)
          setView({
            type: "error",
            message:
              "Could not reach Bodha. Please check your connection and try again.",
          });
      }
    }
    void load();
    return () => controller.abort();
  }, [challengeId, pathId]);
  const current = view.type === "ready" ? view.path.items[view.index] : null;
  const next = view.type === "ready" ? view.path.items[view.index + 1] : null;
  return (
    <div className="workspace-shell">
      <header className="workspace-header">
        <Link className="workspace-brand" href="/">
          bodha
        </Link>
        <span className="workspace-path">
          {view.type === "ready" ? view.path.goal : "Learning workspace"}
        </span>
        <Link className="workspace-home" href="/">
          Your learning
        </Link>
      </header>
      {view.type === "loading" && (
        <main className="workspace-message" aria-live="polite">
          Loading your lesson…
        </main>
      )}
      {view.type === "error" && (
        <main className="workspace-message" role="alert">
          <h1>Couldn’t open this lesson</h1>
          <p>{view.message}</p>
          <Link className="lesson-link" href="/">
            Return to your learning
          </Link>
        </main>
      )}
      {view.type === "ready" && current && (
        <main className="workspace-layout">
          <aside
            className="workspace-outline"
            aria-label="Lessons in this path"
          >
            <p className="workspace-label">YOUR PATH</p>
            <ol>
              {view.path.items.map((item, index) => (
                <li key={item.id}>
                  <Link
                    aria-current={index === view.index ? "page" : undefined}
                    href={`/learn/${encodeURIComponent(item.id)}?path=${encodeURIComponent(pathId)}`}
                  >
                    <span>{String(index + 1).padStart(2, "0")}</span>
                    {item.title}
                  </Link>
                </li>
              ))}
            </ol>
          </aside>
          <article className="workspace-lesson">
            <p className="workspace-counter">
              Lesson {view.index + 1} of {view.path.items.length}
            </p>
            <h1>{current.title}</h1>
            <p className="lesson-copy">{current.lesson}</p>
            <div className="workspace-next">
              <button type="button" disabled={reading || current.read} onClick={markRead}>
                {current.read ? "Marked as read" : reading ? "Saving…" : "Mark as read"}
              </button>
              {readError && <p role="alert">{readError}</p>}
              {next ? (
                <Link
                  className="primary"
                  href={`/learn/${encodeURIComponent(next.id)}?path=${encodeURIComponent(pathId)}`}
                >
                  Next lesson <span aria-hidden="true">→</span>
                </Link>
              ) : (
                <Link className="lesson-link" href="/">
                  Return to your learning
                </Link>
              )}
            </div>
          </article>
          <aside>
            <Mentor key={`mentor:${pathId}:${challengeId}`} pathId={pathId} challengeId={challengeId} />
            {challengeId === "k8s-configmap" ? (
              <ConfigMapPractice key={pathId} pathId={pathId} />
            ) : (
              <LabPanel key={`${pathId}:${challengeId}`} pathId={pathId} challengeId={challengeId} pythonLab={view.path.pythonLab === true} />
            )}
          </aside>
        </main>
      )}
    </div>
  );
}
