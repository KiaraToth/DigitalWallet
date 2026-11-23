import { Panel } from "../../components/ui.jsx";

export function FraudPanel({ fraud }) {
  const latency = Math.min(100, (fraud.average_ms / fraud.time_limit_ms) * 100);

  return (
    <Panel title="Fraud check" tone="kelp">
      <div className="cells">
        <div>
          <span className="label">Rule set version</span>
          <span className="value">{fraud.rule_set_version}</span>
        </div>
        <div>
          <span className="label">Active rules</span>
          <span className="value">{fraud.active_rules}</span>
        </div>
        <div>
          <span className="label">Your sends checked</span>
          <span className="value">{fraud.checked}</span>
        </div>
        <div>
          <span className="label">Declined · held</span>
          <span className="value">
            {fraud.declined} · {fraud.held}
          </span>
        </div>
      </div>
      <div className="panel-body stack-small">
        <div className="between">
          <span className="label">Average check time</span>
          <span className="small">
            {fraud.average_ms.toFixed(1)} ms of {fraud.time_limit_ms} ms, then {fraud.fallback}
          </span>
        </div>
        <div className="meter">
          <span style={{ width: `${latency}%` }} />
        </div>
      </div>
    </Panel>
  );
}
