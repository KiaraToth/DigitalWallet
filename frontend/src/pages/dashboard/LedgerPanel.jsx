import { Panel } from "../../components/ui.jsx";

export function LedgerPanel({ ledger }) {
  return (
    <Panel title="Ledger check">
      <div className="panel-body between">
        <span className="label">Every balance matches its entries</span>
        {ledger.balanced ? (
          <span className="pill ok">Balanced</span>
        ) : (
          <span className="pill bad">
            {ledger.problems} {ledger.problems === 1 ? "problem" : "problems"}
          </span>
        )}
      </div>
    </Panel>
  );
}
