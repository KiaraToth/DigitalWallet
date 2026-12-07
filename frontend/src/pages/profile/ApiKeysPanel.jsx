import { useEffect, useState } from "react";

import { api } from "../../api.js";
import { Feedback, Field, Panel } from "../../components/ui.jsx";
import { formatDateTime } from "../../format.js";
import { useAction, useForm } from "../../hooks.js";

const scopes = {
  wallet: "Wallet: wallets and transfers",
  admin: "Admin: also rules, decisions and held transfers",
};

export function ApiKeysPanel({ user }) {
  const [keys, setKeys] = useState([]);
  const [fresh, setFresh] = useState(null);
  const [copied, setCopied] = useState(false);
  const [form, field, setForm] = useForm({ name: "", scope: "wallet" });
  const [state, run] = useAction();

  const load = () => run(async () => setKeys((await api("GET", "/me/api-keys")).api_keys));
  useEffect(() => {
    load();
  }, []);

  function create(event) {
    event.preventDefault();
    run(async () => {
      const made = await api("POST", "/me/api-keys", form);
      setFresh(made);
      setCopied(false);
      setForm({ name: "", scope: "wallet" });
      setKeys((await api("GET", "/me/api-keys")).api_keys);
    });
  }

  function revoke(id) {
    run(async () => {
      await api("POST", `/me/api-keys/${id}/revoke`);
      if (fresh?.id === id) setFresh(null);
      setKeys((current) => current.filter((key) => key.id !== id));
    });
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(fresh.key);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  return (
    <Panel title="API keys">
      <div className="rows">
        <div>
          <span className="label">New key</span>
          <p className="sub">
            Let a script use your wallets without your password. Give each program its own key and revoke it when you stop using it.
          </p>
          <form className="inline form-grid" onSubmit={create}>
            <Field label="Name">
              <input required maxLength={50} autoComplete="off" placeholder="Load test" {...field("name")} />
            </Field>
            <Field label="Access">
              <select {...field("scope")}>
                <option value="wallet">{scopes.wallet}</option>
                {user.is_admin && <option value="admin">{scopes.admin}</option>}
              </select>
            </Field>
            <button className="btn primary cut" disabled={state.busy}>
              Create key
            </button>
          </form>
          {fresh && (
            <div className="inline secret">
              <span className="label">Copy this key now. It is not shown again.</span>
              <code>{fresh.key}</code>
              <div className="secret-actions">
                <button className="btn small" onClick={copy}>
                  {copied ? "Copied" : "Copy"}
                </button>
                <button className="btn small" onClick={() => setFresh(null)}>
                  I have saved it
                </button>
              </div>
            </div>
          )}
        </div>
        <div>
          <span className="label">Active keys</span>
          <ul className="inline sessions">
            {keys.length === 0 && <li className="sub">No keys yet.</li>}
            {keys.map((key) => (
              <li key={key.id}>
                <div>
                  <strong>{key.name}</strong>
                  <span className="sub">
                    <code>dw_{key.prefix}_…</code> · {key.scope} ·{" "}
                    {key.last_used_at ? `last used ${formatDateTime(key.last_used_at, user.time_zone)}` : "never used"}
                  </span>
                </div>
                <button className="btn small" onClick={() => revoke(key.id)}>
                  Revoke
                </button>
              </li>
            ))}
          </ul>
          <div className="inline">
            <Feedback state={state} />
          </div>
        </div>
      </div>
    </Panel>
  );
}
