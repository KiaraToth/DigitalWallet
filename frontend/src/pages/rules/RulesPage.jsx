import { useState } from "react";

import { api } from "../../api.js";
import { PageHeader, Panel } from "../../components/ui.jsx";
import { describeCondition } from "../../format.js";
import { useData } from "../../hooks.js";
import { RuleEditor } from "./RuleEditor.jsx";
import { RuleHistory } from "./RuleHistory.jsx";

const loadRules = async () => (await api("GET", "/rules")).rules;

export function RulesPage() {
  const { data: rules, error, reload } = useData(loadRules);
  const [selected, setSelected] = useState(null);
  const [historyVersion, setHistoryVersion] = useState(0);

  const rule = rules?.find((candidate) => candidate.rule_id === selected) ?? null;

  async function saved(ruleID) {
    await reload();
    setSelected(ruleID);
    setHistoryVersion((version) => version + 1);
  }

  return (
    <>
      <PageHeader title="Fraud rules" />
      <div className="grid-rules">
        <Panel title="Rules" tone="kelp">
          <div className="panel-body">
            <button className="btn block" onClick={() => setSelected(null)}>
              New rule
            </button>
          </div>
          {error && <p className="panel-body msg bad">{error}</p>}
          <ul className="rule-list">
            {rules?.map((item) => (
              <li key={item.rule_id}>
                <button className={item.rule_id === selected ? "on" : undefined} onClick={() => setSelected(item.rule_id)}>
                  <span className="between">
                    <strong>{item.rule_id}</strong>
                    <span className={`pill ${item.enabled ? "ok" : ""}`}>{item.enabled ? item.action : "off"}</span>
                  </span>
                  <span className="sub">
                    priority {item.priority} · {item.when.all.map(describeCondition).join(" and ")}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </Panel>
        <div className="stack">
          <RuleEditor key={selected ?? "new"} rule={rule} onSaved={saved} />
          {rule && <RuleHistory key={`${rule.rule_id}-${historyVersion}`} ruleID={rule.rule_id} />}
        </div>
      </div>
    </>
  );
}
