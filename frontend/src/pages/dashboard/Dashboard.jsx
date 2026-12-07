import { useEffect, useState } from "react";

import { api } from "../../api.js";
import { PageHeader } from "../../components/ui.jsx";
import { useData } from "../../hooks.js";
import { useSession } from "../../session.jsx";
import { BalancePanel } from "./BalancePanel.jsx";
import { FraudPanel } from "./FraudPanel.jsx";
import { HoldsPanel } from "./HoldsPanel.jsx";
import { LedgerPanel } from "./LedgerPanel.jsx";
import { MoveMoneyPanel } from "./MoveMoneyPanel.jsx";
import { TransferStream } from "./TransferStream.jsx";
import { WalletsPanel } from "./WalletsPanel.jsx";

const refreshEvery = 10_000;

async function loadDashboard() {
  const [wallets, history, overview] = await Promise.all([
    api("GET", "/wallets"),
    api("GET", "/transfers?limit=20"),
    api("GET", "/overview"),
  ]);
  return { wallets, transfers: history.transfers, overview };
}

export function Dashboard() {
  const { user } = useSession();
  const { data, error, reload } = useData(loadDashboard);
  const [selected, setSelected] = useState(null);

  useEffect(() => {
    const timer = setInterval(reload, refreshEvery);
    return () => clearInterval(timer);
  }, [reload]);

  if (!data) return <PageHeader title="Wallets">{error && <span className="msg bad">{error}</span>}</PageHeader>;

  const wallets = data.wallets.wallets;
  const current = wallets.find((wallet) => wallet.id === selected) ?? wallets[0];

  return (
    <>
      <PageHeader title="Wallets">{error && <span className="msg bad">{error}</span>}</PageHeader>
      <div className="grid-main">
        <BalancePanel summary={data.wallets} />
        <FraudPanel fraud={data.overview.fraud} />
      </div>
      <div className="grid-side">
        <div className="stack">
          <TransferStream transfers={data.transfers} myTag={user.tag} timeZone={user.time_zone} isAdmin={user.is_admin} />
          <WalletsPanel wallets={wallets} selected={current?.id} onSelect={setSelected} onChange={reload} />
        </div>
        <div className="stack">
          <MoveMoneyPanel wallets={wallets} wallet={current} onSelect={setSelected} onMoved={reload} />
          {user.is_admin && <HoldsPanel />}
          <LedgerPanel ledger={data.overview.ledger} />
        </div>
      </div>
    </>
  );
}
