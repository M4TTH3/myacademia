// The prototype's dashboard: what is due this week or next, each course from the schedules,
// and the latest learning sessions.

import { useEffect, useMemo, useReducer, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { Icon } from "../components/Icon.tsx";
import { toast } from "../components/Toasts.tsx";
import { why, type Course, type ScheduleFile, type ScheduleItem } from "../lib/api.ts";
import { clock, currentSchedules, dateOf, daysBetween, relDue, summary, weekOf, ymd } from "../lib/due.ts";
import { fileUrl } from "../lib/paths.ts";
import { tick, useSchedule, useScheduleFailed } from "../lib/schedule.ts";
import { sessionSummary, sessionUrl, useSessions } from "../lib/sessions.ts";
import { relative, shortDate } from "../lib/time.ts";
import { CourseLinks, Markdown, Weights } from "../markdown/render.tsx";
import { parse } from "../markdown/parse.ts";

const longDate = new Intl.DateTimeFormat(undefined, { weekday: "long", month: "long", day: "numeric" });
const weekday = new Intl.DateTimeFormat(undefined, { weekday: "short" });
const dayLabel = new Intl.DateTimeFormat(undefined, { weekday: "short", month: "short", day: "numeric" });

type DueView = "week" | "list";

function savedView(): DueView {
  try {
    return localStorage.getItem("due-view") === "list" ? "list" : "week";
  } catch {
    return "week";
  }
}

export function Dashboard() {
  const { courseClass } = useApp();
  const sched = useSchedule();
  const failed = useScheduleFailed();
  const [view, setView] = useState<DueView>(savedView);
  const today = ymd(new Date());

  // A tab left open overnight shows the new day once it is seen again.
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  useEffect(() => {
    const onShow = () => document.visibilityState === "visible" && rerender();
    document.addEventListener("visibilitychange", onShow);
    return () => document.removeEventListener("visibilitychange", onShow);
  }, []);

  const current = useMemo(() => (sched ? currentSchedules(sched.schedules, sched.items, today) : []), [sched, today]);
  const items = useMemo(() => {
    const paths = new Set(current.map((f) => f.path));
    return (sched?.items ?? []).filter((i) => paths.has(i.path));
  }, [sched, current]);

  const show = (v: DueView) => {
    setView(v);
    try {
      localStorage.setItem("due-view", v);
    } catch {
      // storage may be off
    }
  };
  const cls = (term: string, code: string) => courseClass(term + "/" + code);

  let body;
  if (!sched) {
    body = failed ? <div className="empty-state"><p>The schedule could not be loaded.</p></div> : null;
  } else if (sched.schedules.length === 0) {
    body = (
      <div className="empty-state">
        <p>No schedule yet. Ask Claude to set one up, or add a Schedule.md to any folder, with a block for each course and its deadlines as tasks.</p>
      </div>
    );
  } else {
    body = (
      <>
        <div className="sec">
          <h2>{view === "list" ? "Next up" : "This week"}</h2>
          <span className="seg" role="group" aria-label="Show what is due as">
            {(["week", "list"] as const).map((v) => (
              <button key={v} type="button" className={view === v ? "is-on" : undefined} aria-pressed={view === v} onClick={() => show(v)}>
                {v === "week" ? "Week" : "List"}
              </button>
            ))}
          </span>
        </div>
        {view === "week" ? <Week items={items} today={today} cls={cls} /> : <NextUp items={items} today={today} cls={cls} />}

        <div className="sec">
          <h2>Courses</h2>
          {current.map((f) => (
            <a key={f.path} href={fileUrl(f.path)}>{current.length > 1 ? `Open ${f.term || "the"} schedule` : "Open Schedule.md"}</a>
          ))}
        </div>
        {current.map((f) => <Uncovered key={f.path} file={f} items={items} />)}
        <div className="courses">
          {current.flatMap((f) => f.courses.map((c) => (
            <CourseCard key={f.path + "\n" + c.code} file={f} course={c} cls={cls(f.term, c.code)}
              items={items.filter((i) => i.path === f.path && i.course === c.code)} />
          )))}
        </div>
      </>
    );
  }

  return (
    <>
      <Bar here="Dashboard" />
      <div className="page">
        <h1 className="page-title">{longDate.format(new Date())}</h1>
        {sched && sched.schedules.length > 0 && <p className="page-sub">{summary(items, today)}</p>}
        {body}
        <RecentSessions />
      </div>
    </>
  );
}

function RecentSessions() {
  const { codeClass } = useApp();
  const list = useSessions()?.sessions.slice(0, 5) ?? [];
  if (list.length === 0) return null;
  return (
    <>
      <h2 className="sec">Recent sessions</h2>
      <ul className="list">
        {list.map((s) => (
          <li key={s.id}>
            <a className="row" href={sessionUrl(s.id)}>
              <Icon name="chat" />
              <span className="what">
                <b>{s.title}</b>
                <span className={s.course ? codeClass(s.course) : undefined}>
                  {s.course && <span className="dot" />}
                  {s.course ? `${s.course}, ${sessionSummary(s).toLowerCase()}` : sessionSummary(s)}
                </span>
              </span>
              <span className="when">{relative(s.lastActive)}</span>
            </a>
          </li>
        ))}
      </ul>
    </>
  );
}

/** Says why a schedule's deadlines have no card: only a course block makes one. */
function Uncovered({ file, items }: { file: ScheduleFile; items: ScheduleItem[] }) {
  const n = items.filter((i) => i.path === file.path && !i.course).length;
  if (n === 0 && file.courses.length > 0) return null;
  return (
    <p className="page-note">
      <a href={fileUrl(file.path)}>{file.path}</a>{" "}
      {n === 0 ? "has no courses yet." : n === 1 ? "has a deadline outside a course." : `has ${n} deadlines outside a course.`}{" "}
      A course starts with a line such as <code>{":::{schedule:course code=CS451} Name"}</code> and ends with <code>:::</code>.
    </p>
  );
}

type ClassOf = (term: string, code: string) => string;

/** A deadline's course and title, opening it in its schedule. */
function ItemLink({ item, course = false }: { item: ScheduleItem; course?: boolean }) {
  return <a className="t" href={fileUrl(item.path, "L" + item.line)} title={item.title}>{course && <b>{item.course}</b>}{item.title}</a>;
}

function Week({ items, today, cls }: { items: ScheduleItem[]; today: string; cls: ClassOf }) {
  const late = items.filter((i) => !i.done && i.due && i.due < today);
  const list = (due: ScheduleItem[], when: (i: ScheduleItem) => string) => (
    <ul className="day-items">
      {due.map((i) => (
        <li key={i.id} className={"due " + cls(i.term, i.course) + (i.done ? " is-done" : "")}>
          <Tick item={i} />
          <span><ItemLink item={i} course />{when(i) && <span className="faint">{when(i)}</span>}</span>
        </li>
      ))}
    </ul>
  );
  return (
    <div className="week">
      {late.length > 0 && (
        <section className="overdue">
          <h3 className="day-head"><span>Overdue</span><span className="num">{late.length}</span></h3>
          {list(late, (i) => shortDate(i.due))}
        </section>
      )}
      <ol className="days">
        {weekOf(today).map((d) => {
          const due = items.filter((i) => i.due === d);
          const isToday = d === today;
          return (
            <li key={d} className={"day" + (isToday ? " is-today" : due.length ? "" : " is-empty")}>
              <div className="day-head">
                <span>{isToday ? "Today" : weekday.format(dateOf(d))}</span>
                <span className="dom num">{dateOf(d).getDate()}</span>
              </div>
              {due.length > 0 && list(due, (i) => i.time && clock(i.time))}
            </li>
          );
        })}
      </ol>
    </div>
  );
}

/** Everything not done, across every course, soonest first. */
function NextUp({ items, today, cls }: { items: ScheduleItem[]; today: string; cls: ClassOf }) {
  const open = items.filter((i) => !i.done && i.due);
  return (
    <ul className="list tasks">
      {open.length === 0 && <li><span className="none">Nothing left to hand in.</span></li>}
      {open.map((i) => (
        <li key={i.id} className={cls(i.term, i.course) + (daysBetween(today, i.due) <= 3 ? " is-soon" : "")}>
          <Tick item={i} />
          <ItemLink item={i} course />
          <span className="when">
            <span className="rel">{relDue(i.due, today)}</span>
            <span className="d num">{dayLabel.format(dateOf(i.due))}{i.time && ", " + clock(i.time)}</span>
          </span>
        </li>
      ))}
    </ul>
  );
}

function Tick({ item }: { item: ScheduleItem }) {
  return (
    <button className="tick" type="button" aria-label={(item.done ? "Mark as not done: " : "Mark as done: ") + item.title}
      onClick={() => tick(item, !item.done).catch((e) => toast(why(e)))}>
      <Icon name="check" />
    </button>
  );
}

function CourseCard({ file, course, items, cls }: { file: ScheduleFile; course: Course; items: ScheduleItem[]; cls: string }) {
  const done = items.filter((i) => i.done).length;
  const next = items.find((i) => !i.done);
  return (
    <article className={"course " + cls}>
      <div className="course-head">
        <span className="dot" />
        <span className="course-code">{course.code}</span>
        <span className="course-count num">{done} of {items.length} done</span>
      </div>
      <p className="course-name">{course.name}</p>
      <div className="progress"><span style={{ width: items.length ? `${Math.round((100 * done) / items.length)}%` : 0 }} /></div>
      {items.length > 0 && (
        <ul className="items">
          {items.map((i) => (
            <li key={i.id} className={i.done ? "is-done" : i === next ? "is-next" : undefined}>
              <Tick item={i} />
              <ItemLink item={i} />
              <span className="d num">{i.due && shortDate(i.due)}</span>
            </li>
          ))}
        </ul>
      )}
      {course.weights.length > 0 && <Weights weights={course.weights} />}
      {(course.links.length > 0 || course.notes) && <CourseFoot file={file} course={course} />}
    </article>
  );
}

function CourseFoot({ file, course }: { file: ScheduleFile; course: Course }) {
  const { links, openSource } = useApp();
  const tokens = useMemo(() => (course.notes ? parse(course.notes).tokens : null), [course.notes]);
  const o = { notePath: file.path, links, openSource, ancestors: [] };
  return (
    <div className="course-foot">
      <CourseLinks links={course.links} o={o} />
      {tokens && (
        <details className="fold">
          <summary>Times and policies</summary>
          <Markdown tokens={tokens} opts={o} />
        </details>
      )}
    </div>
  );
}
