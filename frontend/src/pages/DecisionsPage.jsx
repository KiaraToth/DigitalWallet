import { useEffect, useState } from "react";
import { useSearchParams } from "react-router";

import { api } from "../api.js";
import { Feedback, Field, PageHeader, Panel } from "../components/ui.jsx";
import { describeInput, formatDateTime } from "../format.js";
import { useAction, useData, useForm } from "../hooks.js";
import { useSession } from "../session.jsx";

async function loadBase() {
  const { base, currencies } = await api("GET", "/currencies");
  return currencies.find((currency) => currency.code === base);
}

export function DecisionsPage() {
  const { user } = useSession();
  const { data: base } = useData(loadBase);
  const [params] = useSearchParams();
  const [filter, field] = useForm({ account: "", transfer: params.get("transfer") ?? "", rule: "" });
  const [decisions, setDecisions] = useState(null);
  const [replays, setReplays] = useState({});
  const [state, run] = useAction();

  function search(event) {
    event?.preventDefault();
    const query = new URLSearchParams({ ...filter, limit: "100" });
    run(async () => setDecisions((await api("GET", `/decisions?${query}`)).decisions));
  }

  useEffect(() => {
    search();
  }, []);

  function replay(id) {
    run(async () => {
      const result = await api("POST", `/decisions/${id}/replay`);
      setReplays((current) => ({ ...current, [id]: result }));
    });
  }

  return (
    <>
      <PageHeader title="Fraud decisions" />
      <Panel title="Search">
        <form className="panel-body form-grid three" onSubmit={search}>
          <Field label="Wallet ID">
            <input autoComplete="off" {...field("account")} />
          </Field>
          <Field label="Transfer ID">
            <input autoComplete="off" {...field("transfer")} />
          </Field>
          <Field label="Rule">
            <input autoComplete="off" {...field("rule")} />
          </Field>
          <button className="btn primary cut" disabled={state.busy}>
            Search
          </button>
          <Feedback state={state} />
        </form>
      </Panel>
      {decisions && (
        <Panel title={`${decisions.length} ${decisions.length === 1 ? "decision" : "decisions"}`}>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Answer</th>
                  <th>Rule</th>
                  <th>Inputs</th>
                  <th className="num">Check time</th>
                  <th>Replay</th>
                </tr>
              </thead>
              <tbody>
                {decisions.map((decision) => (
                  <tr key={decision.id}>
                    <td>
                      {formatDateTime(decision.created_at, user.time_zone)}
                      <span className="sub">
                        decision #{decision.id} · version {decision.rule_set_version}
                      </span>
                    </td>
                    <td>
                      <span className={`pill ${decision.answer === "allow" ? "ok" : "bad"}`}>{decision.answer}</span>
                      {decision.fallback && <span className="sub">time limit reached</span>}
                    </td>
                    <td>{decision.rule_id ?? "—"}</td>
                    <td className="inputs">
                      {base &&
                        Object.entries(decision.inputs ?? {}).map(([name, value]) => (
                          <span key={name} className="sub">
                            {describeInput(name, value, base)}
                          </span>
                        ))}
                    </td>
                    <td className="num">{decision.duration_ms.toFixed(1)} ms</td>
                    <td>
                      {replays[decision.id] ? (
                        <span className={`pill ${replays[decision.id].matches ? "ok" : "bad"}`}>
                          {replays[decision.id].matches ? "Same answer" : "Different answer"}
                        </span>
                      ) : (
                        !decision.fallback && (
                          <button className="btn small" onClick={() => replay(decision.id)}>
                            Replay
                          </button>
                        )
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}
