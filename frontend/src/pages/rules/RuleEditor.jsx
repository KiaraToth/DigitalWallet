import { useState } from "react";

import { api } from "../../api.js";
import { Feedback, Field, Panel } from "../../components/ui.jsx";
import { useAction } from "../../hooks.js";

const metrics = { amount: "Amount", transfer_count: "Number of sends", transfer_sum: "Total sent" };
const operators = [">", ">=", "<", "<=", "=="];
const newCondition = { metric: "amount", window_seconds: "60", op: ">", value: "" };

function draftFrom(rule) {
  if (!rule) return { rule_id: "", enabled: true, action: "hold", priority: "50", conditions: [{ ...newCondition }] };
  return {
    rule_id: rule.rule_id,
    enabled: rule.enabled,
    action: rule.action,
    priority: String(rule.priority),
    conditions: rule.when.all.map((condition) => ({
      metric: condition.metric,
      window_seconds: String(condition.window_seconds ?? 60),
      op: condition.op,
      value: String(condition.value),
    })),
  };
}

function ruleFrom(draft) {
  return {
    rule_id: draft.rule_id.trim(),
    priority: Number(draft.priority),
    action: draft.action,
    when: {
      all: draft.conditions.map(({ metric, window_seconds, op, value }) =>
        metric === "amount" ? { metric, op, value } : { metric, window_seconds: Number(window_seconds), op, value },
      ),
    },
  };
}

export function RuleEditor({ rule, onSaved }) {
  const [draft, setDraft] = useState(() => draftFrom(rule));
  const [state, run] = useAction();

  const set = (name) => (event) => setDraft((current) => ({ ...current, [name]: event.target.value }));
  const setCondition = (index, name) => (event) =>
    setDraft((current) => ({
      ...current,
      conditions: current.conditions.map((condition, i) => (i === index ? { ...condition, [name]: event.target.value } : condition)),
    }));
  const addCondition = () => setDraft((current) => ({ ...current, conditions: [...current.conditions, { ...newCondition }] }));
  const removeCondition = (index) =>
    setDraft((current) => ({ ...current, conditions: current.conditions.filter((_, i) => i !== index) }));

  function test() {
    run(async () => {
      const result = await api("POST", "/rules/test", ruleFrom(draft));
      return `Against ${result.checked + result.skipped} recent decisions: ${result.changed} would change, ${result.skipped} skipped for missing inputs.`;
    });
  }

  function save(event) {
    event.preventDefault();
    run(async () => {
      const id = draft.rule_id.trim();
      if (draft.enabled) {
        await api("PUT", `/rules/${id}`, ruleFrom(draft));
      } else {
        await api("POST", `/rules/${id}/disable`);
      }
      await onSaved(id);
      return draft.enabled ? "Saved as a new version." : "Disabled as a new version.";
    });
  }

  return (
    <Panel title={rule ? `Edit ${rule.rule_id}` : "New rule"}>
      <form onSubmit={save}>
        <div className="panel-body form-grid">
          <Field label="Rule ID">
            <input required readOnly={Boolean(rule)} value={draft.rule_id} onChange={set("rule_id")} />
          </Field>
          <Field label="Status">
            <select
              value={draft.enabled ? "on" : "off"}
              onChange={(event) => setDraft((current) => ({ ...current, enabled: event.target.value === "on" }))}
            >
              <option value="on">Enabled</option>
              {rule && <option value="off">Disabled</option>}
            </select>
          </Field>
          <Field label="Answer">
            <select value={draft.action} onChange={set("action")}>
              <option value="allow">Allow</option>
              <option value="hold">Hold</option>
              <option value="decline">Decline</option>
            </select>
          </Field>
          <Field label="Priority (lower runs first)">
            <input required type="number" step="1" value={draft.priority} onChange={set("priority")} />
          </Field>
        </div>
        <div className="panel-body conditions">
          <span className="label">When all of these hold</span>
          {draft.conditions.map((condition, index) => (
            <div key={index} className="condition">
              <select aria-label="Metric" value={condition.metric} onChange={setCondition(index, "metric")}>
                {Object.entries(metrics).map(([name, label]) => (
                  <option key={name} value={name}>
                    {label}
                  </option>
                ))}
              </select>
              {condition.metric !== "amount" && (
                <input
                  aria-label="Window in seconds"
                  type="number"
                  min="1"
                  value={condition.window_seconds}
                  onChange={setCondition(index, "window_seconds")}
                />
              )}
              <select aria-label="Operator" value={condition.op} onChange={setCondition(index, "op")}>
                {operators.map((op) => (
                  <option key={op}>{op}</option>
                ))}
              </select>
              <input
                aria-label="Value"
                required
                inputMode="decimal"
                placeholder={condition.metric === "transfer_count" ? "sends" : "EUR"}
                value={condition.value}
                onChange={setCondition(index, "value")}
              />
              <button type="button" className="btn small" disabled={draft.conditions.length === 1} onClick={() => removeCondition(index)}>
                Remove
              </button>
            </div>
          ))}
          <button type="button" className="btn small" onClick={addCondition}>
            Add condition
          </button>
        </div>
        <div className="panel-foot">
          <Feedback state={state} />
          <button type="button" className="btn" disabled={state.busy || !draft.enabled} onClick={test}>
            Test rule
          </button>
          <button className="btn primary cut" disabled={state.busy}>
            Save rule version
          </button>
        </div>
      </form>
    </Panel>
  );
}
