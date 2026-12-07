import { Link } from "react-router";

import { initials } from "../format.js";

export function Field({ label, children }) {
  return (
    <label className="field">
      <span className="label">{label}</span>
      {children}
    </label>
  );
}

export function Feedback({ state }) {
  if (state.error) return <p className="msg bad">{state.error}</p>;
  if (state.done) return <p className="msg ok">{state.done}</p>;
  return null;
}

export function Avatar({ name, large = false }) {
  return <span className={large ? "avatar large" : "avatar"}>{initials(name)}</span>;
}

export function Brand() {
  return (
    <Link to="/" className="brand">
      Digital Wallet
    </Link>
  );
}

export function PageHeader({ title, children }) {
  return (
    <header className="topbar round">
      <h1 className="title">{title}</h1>
      {children && <div className="actions">{children}</div>}
    </header>
  );
}

export function Panel({ title, tone = "", actions, children }) {
  return (
    <section className={`panel round ${tone}`}>
      {title && (
        <div className="panel-head">
          <h2>{title}</h2>
          {actions}
        </div>
      )}
      {children}
    </section>
  );
}
