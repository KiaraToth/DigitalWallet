export function BalancePanel({ summary }) {
  const base = summary.base_currency;

  return (
    <section className="panel cut accent balance">
      <div className="panel-head">
        <h2>Total balance</h2>
      </div>
      <div className="balance-body">
        <div className="main">
          <span className="label">Balance</span>
          <span className="big">
            {summary.total} {base}
          </span>
          <span className="sub">
            {summary.wallets.length} {summary.wallets.length === 1 ? "wallet" : "wallets"}, shown in {base}
          </span>
        </div>
        <div className="side">
          <div>
            <span className="label">Available</span>
            <span className="value">
              {summary.available} {base}
            </span>
          </div>
          <div>
            <span className="label">Held for review</span>
            <span className="value">
              {summary.held} {base}
            </span>
          </div>
        </div>
      </div>
    </section>
  );
}
