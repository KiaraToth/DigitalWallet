import { useEffect, useState } from "react";

import { api } from "../../api.js";
import { Feedback, Field, Panel } from "../../components/ui.jsx";
import { describeDevice, formatDateTime } from "../../format.js";
import { useAction, useForm } from "../../hooks.js";

export function SecurityPanel({ user }) {
  const [sessions, setSessions] = useState([]);
  const [changing, setChanging] = useState(false);
  const [form, field, setForm] = useForm({ current_password: "", new_password: "" });
  const [passwordState, runPassword] = useAction();
  const [sessionsState, runSessions] = useAction();

  const loadSessions = () => runSessions(async () => setSessions((await api("GET", "/me/sessions")).sessions));
  useEffect(() => {
    loadSessions();
  }, []);

  function changePassword(event) {
    event.preventDefault();
    runPassword(async () => {
      await api("POST", "/me/password", form);
      setForm({ current_password: "", new_password: "" });
      setChanging(false);
      await loadSessions();
    }, "Password changed. Your other devices were signed out.");
  }

  function signOutSession(id) {
    runSessions(async () => {
      await api("POST", `/me/sessions/${id}/revoke`);
      setSessions((current) => current.filter((session) => session.id !== id));
    });
  }

  return (
    <Panel title="Security">
      <div className="rows">
        <div>
          <span className="label">Password</span>
          <button className="btn small" onClick={() => setChanging(!changing)}>
            {changing ? "Cancel" : "Change password"}
          </button>
          {changing && (
            <form className="inline form-grid" onSubmit={changePassword}>
              <Field label="Current password">
                <input type="password" autoComplete="current-password" required {...field("current_password")} />
              </Field>
              <Field label="New password">
                <input type="password" autoComplete="new-password" minLength={8} maxLength={72} required {...field("new_password")} />
              </Field>
              <button className="btn primary cut" disabled={passwordState.busy}>
                Save new password
              </button>
            </form>
          )}
          <div className="inline">
            <Feedback state={passwordState} />
          </div>
        </div>
        <div>
          <span className="label">Signed-in devices</span>
          <ul className="inline sessions">
            {sessions.map((session) => (
              <li key={session.id}>
                <div>
                  <strong>{describeDevice(session.user_agent)}</strong>
                  <span className="sub">
                    Last active {formatDateTime(session.last_seen_at, user.time_zone)}
                    {session.remember && " · remembered"}
                  </span>
                </div>
                {session.current ? (
                  <span className="pill ok">This device</span>
                ) : (
                  <button className="btn small" onClick={() => signOutSession(session.id)}>
                    Sign out
                  </button>
                )}
              </li>
            ))}
          </ul>
          <div className="inline">
            <Feedback state={sessionsState} />
          </div>
        </div>
      </div>
    </Panel>
  );
}
