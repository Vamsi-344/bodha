"use client";

import { FormEvent, useCallback, useEffect, useState } from "react";
import Link from "next/link";

type User = { email: string; csrfToken: string };
type Challenge = { id: string; domain: string; title: string; lesson: string; read?: boolean; attempts?: number; passed?: boolean };
const domainLabels: Record<string, string> = { dsa: "Data Structures & Algorithms", go: "Go Backend", k8s: "Kubernetes" };
type Path = {
  id: string;
  domain: string;
  goal: string;
  level: string;
  minutesPerDay: number;
  language: string;
  diagnosticReview?: boolean;
  pythonLab?: boolean;
  assessment?: { stage: "developing" | "demonstrated"; recommendation: string };
  items?: Challenge[];
  progress?: {read: number; demonstrated: number; total: number; next?: string};
};
const questions: Record<
  string,
  { id: string; text: string; options: [string, string][] }[]
> = {
  dsa: [
    {
      id: "dsa-1",
      text: "What must binary search assume about its input?",
      options: [
        ["sorted", "It is sorted"],
        ["unique", "It contains only positive numbers"],
      ],
    },
    {
      id: "dsa-2",
      text: "Which input is useful for checking a boundary?",
      options: [
        ["empty", "An empty array"],
        ["long", "Only a long array"],
      ],
    },
    {
      id: "dsa-3",
      text: "What happens to the search interval at each step?",
      options: [
        ["halve", "It becomes smaller"],
        ["grow", "It always grows"],
      ],
    },
  ],
  k8s: [
    { id: "k8s-1", text: "What runs one or more containers in Kubernetes?", options: [["pod", "Pod"], ["service", "Service"]] },
    { id: "k8s-2", text: "Where can an app read non-sensitive configuration?", options: [["configmap", "ConfigMap"], ["replicaset", "ReplicaSet"]] },
    { id: "k8s-3", text: "What does readiness control?", options: [["traffic", "Whether the Pod can receive traffic"], ["restart", "Whether the container is restarted"]] },
  ],
  go: [
    {
      id: "go-1",
      text: "Which status can describe invalid request input?",
      options: [
        ["400", "400 Bad Request"],
        ["200", "200 OK"],
      ],
    },
    {
      id: "go-2",
      text: "Which status commonly signals a created resource?",
      options: [
        ["201", "201 Created"],
        ["404", "404 Not Found"],
      ],
    },
    {
      id: "go-3",
      text: "What format can an API use for structured request data?",
      options: [
        ["json", "JSON"],
        ["binary", "Only plain prose"],
      ],
    },
  ],
};
async function api<T>(url: string, options?: RequestInit): Promise<T> {
  const response = await fetch(`/api/v1${url}`, {
    signal: AbortSignal.timeout(60_000),
    ...options,
    headers: {
      ...(options?.body ? { "Content-Type": "application/json" } : {}),
      ...options?.headers,
    },
  });
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    throw new Error(
      data?.error?.message || "Something went wrong. Please try again.",
    );
  }
  return response.status === 204 ? (undefined as T) : response.json();
}
export default function Home() {
  const [user, setUser] = useState<User | null>(null),
    [paths, setPaths] = useState<Path[]>([]),
    [catalog, setCatalog] = useState<Challenge[]>([]),
    [selected, setSelected] = useState<Path | null>(null);
  const [screen, setScreen] = useState<"home" | "auth" | "new" | "path">(
      "home",
    ),
    [register, setRegister] = useState(true),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const [domain, setDomain] = useState("dsa");
  const [pathError, setPathError] = useState("");
  const refresh = useCallback(async () => {
    const [me, cs] = await Promise.all([
      api<User>("/me").catch(() => null),
      api<{ challenges: Challenge[] }>("/catalog"),
    ]);
    setUser(me);
    setCatalog(cs.challenges);
    if (me) setPaths((await api<{ items: Path[] }>("/paths")).items);
  }, []);
  useEffect(() => {
    let active = true;
    Promise.all([
      api<User>("/me").catch(() => null),
      api<{ challenges: Challenge[] }>("/catalog"),
    ])
      .then(async ([me, cs]) => {
        const saved = me
          ? await api<{ items: Path[] }>("/paths")
          : { items: [] };
        if (active) {
          setUser(me);
          setCatalog(cs.challenges);
          setPaths(saved.items);
        }
      })
      .catch(() => {
        if (active)
          setError("Could not reach the server. Start the API and try again.");
      });
    return () => {
      active = false;
    };
  }, []);
  async function submitAuth(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const form = new FormData(e.currentTarget);
    try {
      await api(register ? "/auth/register" : "/auth/login", {
        method: "POST",
        body: JSON.stringify(Object.fromEntries(form)),
      });
      await refresh();
      setScreen("home");
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }
  async function createPath(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!user || busy) return;
    setPathError("");
    const form = new FormData(e.currentTarget);
    const goal = String(form.get("goal") ?? "").trim();
    const minutesPerDay = Number(form.get("minutesPerDay"));
    const diagnosticAnswers = Object.fromEntries(questions[domain].map(({ id }) => [id, form.get(id)]));
    if (goal.length < 3 || goal.length > 500) {
      setPathError("Enter a learning goal between 3 and 500 characters.");
      return;
    }
    if (!Number.isInteger(minutesPerDay) || minutesPerDay < 5 || minutesPerDay > 240) {
      setPathError("Enter a whole number of minutes between 5 and 240.");
      return;
    }
    if (Object.values(diagnosticAnswers).some((answer) => !answer)) {
      setPathError("Choose an answer for each of the three diagnostic questions.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const result = await api<{ id: string }>("/paths", {
        method: "POST",
        headers: { "X-CSRF-Token": user.csrfToken },
        body: JSON.stringify({
          domain,
          goal,
          level: form.get("level"),
          minutesPerDay,
          language: form.get("language"),
          diagnosticAnswers,
        }),
      });
      const path: Path = { id: result.id, domain, goal, minutesPerDay, level: String(form.get("level")), language: String(form.get("language")) };
      setPaths((saved) => [path, ...saved]);
      if (!(await openPath(path.id))) {
        setError("Your path was saved. Open it from Your learning to try again.");
        setScreen("home");
      }
    } catch (err) {
      setPathError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }
  async function openPath(id: string) {
    try {
      setError("");
      setSelected(await api<Path>(`/paths/${id}`));
      setScreen("path");
      return true;
    } catch (err) {
      setError((err as Error).message);
      return false;
    }
  }
  async function logout() {
    if (!user) return;
    try {
      await api("/auth/logout", {
        method: "POST",
        headers: { "X-CSRF-Token": user.csrfToken },
        body: "{}",
      });
      setUser(null);
      setPaths([]);
      setSelected(null);
      setScreen("home");
    } catch (err) {
      setError((err as Error).message);
    }
  }
  return (
    <div className="shell">
      <header className="topbar">
        <button
          className="brand"
          onClick={() => setScreen("home")}
          aria-label="Bodha home"
        >
          <span className="brand-mark">b.</span>
          <span>bodha</span>
        </button>
        <nav aria-label="Main navigation">
          <button onClick={() => setScreen("home")}>Your learning</button>
          {user ? (
            <button onClick={logout}>Sign out</button>
          ) : (
            <button
              onClick={() => {
                setScreen("auth");
                setError("");
              }}
            >
              Sign in
            </button>
          )}
        </nav>
      </header>
      <main>
        {error && (
          <div role="alert" className="notice error">
            {error}
          </div>
        )}
        {screen === "auth" ? (
          <section className="form-page">
            <button className="back" onClick={() => setScreen("home")}>
              ← Back to home
            </button>
            <h1>{register ? "Begin with an invitation." : "Welcome back."}</h1>
            <p className="lead">
              {register
                ? "Bodha is in a small, invite-only preview."
                : "Sign in to continue your learning path."}
            </p>
            <form onSubmit={submitAuth} className="form-stack">
              {register && (
                <label>
                  Invitation code
                  <input name="invite" required autoComplete="off" />
                </label>
              )}
              <label>
                Email
                <input
                  name="email"
                  type="email"
                  required
                  autoComplete="email"
                />
              </label>
              <label>
                Password
                <input
                  name="password"
                  type="password"
                  required
                  minLength={12}
                  maxLength={128}
                  autoComplete={register ? "new-password" : "current-password"}
                />
              </label>
              <button className="primary" disabled={busy}>
                {busy
                  ? "Please wait…"
                  : register
                    ? "Create account"
                    : "Sign in"}
              </button>
            </form>
            <button
              className="text-button"
              onClick={() => {
                setRegister(!register);
                setError("");
              }}
            >
              {register
                ? "Already have an account? Sign in"
                : "Have an invitation? Create an account"}
            </button>
          </section>
        ) : screen === "new" && user ? (
          <section className="form-page wide">
            <button className="back" onClick={() => setScreen("home")}>
              ← Your learning
            </button>
            <h1>Make a little progress every day.</h1>
            <p className="lead">
              Choose a focus and we’ll put the available lessons in order. Your
              diagnostic is a starting point, not a grade.
            </p>
            <form onSubmit={createPath} onChange={() => setPathError("")} className="form-stack" noValidate>
              <label>
                Learning focus
                <select
                  value={domain}
                  onChange={(e) => {
                    setDomain(e.target.value);
                  }}
                >
                  <option value="dsa">
                    Data structures & algorithms · Python
                  </option>
                  <option value="go">Backend engineering · Go</option>
                  <option value="k8s">Kubernetes · Workload operations</option>
                </select>
              </label>
              <label>
                What would you like to learn?
                <textarea
                  name="goal"
                  minLength={3}
                  maxLength={500}
                  placeholder="For example, become more confident with search algorithms"
                  required
                />
              </label>
              <div className="fields">
                <label>
                  Experience
                  <select name="level">
                    <option value="beginner">Beginner</option>
                    <option value="intermediate">Intermediate</option>
                  </select>
                </label>
                <label>
                  Minutes per day
                  <input
                    name="minutesPerDay"
                    type="number"
                    min="5"
                    max="240"
                    defaultValue="30"
                    required
                  />
                </label>
                <label>
                  Mentor language
                  <select name="language">
                    <option value="en-IN">English</option>
                    <option value="te-IN">Telugu</option>
                    <option value="hi-IN">Hindi</option>
                  </select>
                </label>
              </div>
              <div className="diagnostic">
                <h2>A quick starting point</h2>
                <p>Three questions help capture what you know today.</p>
                {questions[domain].map((q, i) => (
                  <fieldset key={q.id}>
                    <legend>
                      {i + 1}. {q.text}
                    </legend>
                    {q.options.map(([value, label]) => (
                      <label className="choice" key={value}>
                        <input
                          required
                          type="radio"
                          name={q.id}
                          value={value}
                        />
                        {label}
                      </label>
                    ))}
                  </fieldset>
                ))}
              </div>
              {pathError && <p className="notice error" role="alert">{pathError}</p>}
              <button className="primary" disabled={busy}>
                {busy ? "Creating path…" : "Create my path"}
              </button>
            </form>
          </section>
        ) : screen === "path" && selected ? (
          <section>
            <button className="back" onClick={() => setScreen("home")}>
              ← Your learning
            </button>
            <div className="section-heading">
              <div>
                <p className="overline">
                  {domainLabels[selected.domain]}
                </p>
                <h1>{selected.goal}</h1>
                <p className="lead">
                  {selected.minutesPerDay} minutes a day · {selected.level} ·{" "}
                  {selected.language}
                </p>
              </div>
            </div>
            <p className="path-note">
              {selected.diagnosticReview
                ? "Your diagnostic suggested a short review, so your path starts with the foundations."
                : "Your diagnostic points to starting with the core lessons."}
            </p>
            {selected.progress && (
              <section aria-label="Roadmap progress" className="path-note">
                <p>{selected.progress.read} of {selected.progress.total} lessons read · {selected.progress.demonstrated} skills demonstrated</p>
                <progress aria-label="Lessons read" value={selected.progress.read} max={Math.max(1, selected.progress.total)} />
                {selected.progress.next && <p><Link className="lesson-link" href={`/learn/${encodeURIComponent(selected.progress.next)}?path=${encodeURIComponent(selected.id)}`}>Continue roadmap →</Link></p>}
              </section>
            )}
            <div className="path-list">
              {selected.items?.map((item, i) => (
                <article className="lesson-row" key={item.id}>
                  <span className="lesson-index">
                    {String(i + 1).padStart(2, "0")}
                  </span>
                  <div>
                    <h2>{item.title}</h2>
                    <p>{item.lesson}</p>
                    <Link
                      className="lesson-link"
                      href={`/learn/${encodeURIComponent(item.id)}?path=${encodeURIComponent(selected.id)}`}
                    >
                      {selected.pythonLab && item.id === "dsa-binary-search" ? "Open lesson and lab" : "Read lesson"} <span aria-hidden="true">→</span>
                    </Link>
                  </div>
                  <span className="status">{item.passed ? "Demonstrated" : item.attempts ? "Practicing" : item.read ? "Read" : selected.pythonLab && item.id === "dsa-binary-search" ? "Python lab" : "Ready to read"}</span>
                </article>
              ))}
            </div>
            {selected.assessment && (
              <section aria-label="Latest practice assessment">
                <h2>Binary search {selected.assessment.stage}</h2>
                <p>{selected.assessment.recommendation}</p>
              </section>
            )}
          </section>
        ) : (
          <>
            <section className="hero">
              <div>
                <p className="eyebrow">LEARN WITH INTENTION</p>
                <h1>
                  Understanding comes from <em>doing.</em>
                </h1>
                <p className="lead">
                  A thoughtful path from learning a concept to putting it into
                  practice, one step at a time.
                </p>
                <button
                  className="primary"
                  onClick={() => {
                    setError("");
                    setScreen(user ? "new" : "auth");
                  }}
                >
                  {user
                    ? "Create a learning path"
                    : "Get started with an invite"}{" "}
                  <span aria-hidden="true">↗</span>
                </button>
              </div>
              <aside className="hero-aside">
                <span className="aside-number">
                  A quieter way
                  <br />
                  to get better.
                </span>
                <p>
                  Learn the idea.
                  <br />
                  Practice with purpose.
                  <br />
                  Build on what you know.
                </p>
              </aside>
            </section>
            {user && (
              <section className="section">
                <div className="section-heading">
                  <div>
                    <p className="overline">YOUR LEARNING</p>
                    <h2>Pick up where you left off.</h2>
                  </div>
                  <button
                    className="text-button"
                    onClick={() => setScreen("new")}
                  >
                    + New path
                  </button>
                </div>
                {paths.length ? (
                  <div className="path-list">
                    {paths.map((p) => (
                      <button
                        className="path-row"
                        key={p.id}
                        onClick={() => openPath(p.id)}
                      >
                        <span className="path-symbol">
                          {p.domain === "dsa" ? "{ }" : p.domain === "go" ? "go" : "k8s"}
                        </span>
                        <span>
                          <strong>{p.goal}</strong>
                          <small>
                            {domainLabels[p.domain]}{" "}
                            · {p.minutesPerDay} min/day
                          </small>
                        </span>
                        <span aria-hidden="true">↗</span>
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="empty">
                    <p>
                      No paths yet. Start with a goal, and we’ll help you find a
                      place to begin.
                    </p>
                    <button
                      className="text-button"
                      onClick={() => setScreen("new")}
                    >
                      Create your first path →
                    </button>
                  </div>
                )}
              </section>
            )}
            <section className="section">
              <div className="section-heading">
                <div>
                  <p className="overline">EXPLORE THE CATALOG</p>
                  <h2>Start with the fundamentals.</h2>
                </div>
                <p>Small, focused lessons for skills you can use.</p>
              </div>
              <div className="catalog-grid">
                <article>
                  <div className="catalog-tag">PYTHON · DSA</div>
                  <h3>Think in patterns.</h3>
                  <p>
                    Explore search, boundaries and the details that make an
                    algorithm work.
                  </p>
                  <span>
                    {catalog.filter((c) => c.domain === "dsa").length} lessons
                    in the catalog
                  </span>
                </article>
                <article>
                  <div className="catalog-tag">GO · BACKEND</div>
                  <h3>Build for the web.</h3>
                  <p>
                    Practice the foundations of reliable request validation and
                    responses.
                  </p>
                  <span>
                    {catalog.filter((c) => c.domain === "go").length} lessons in
                    the catalog
                  </span>
                </article>
                <article>
                  <div className="catalog-tag">KUBERNETES</div>
                  <h3>Understand the system.</h3>
                  <p>
                    Learn how workloads use configuration and how readiness changes traffic.
                  </p>
                  <span>{catalog.filter((c) => c.domain === "k8s").length} lessons in the catalog</span>
                </article>
              </div>
            </section>
          </>
        )}
      </main>
      <footer>
        <span className="brand-footer">bodha</span>
        <span>Learn → Practice → Validate → Adapt</span>
        <span>Built for curious minds.</span>
      </footer>
    </div>
  );
}
