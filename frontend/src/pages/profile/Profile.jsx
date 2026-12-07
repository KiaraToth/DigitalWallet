import { PageHeader } from "../../components/ui.jsx";
import { useSession } from "../../session.jsx";
import { AccessPanel } from "./AccessPanel.jsx";
import { ApiKeysPanel } from "./ApiKeysPanel.jsx";
import { DetailsPanel } from "./DetailsPanel.jsx";
import { SecurityPanel } from "./SecurityPanel.jsx";
import { SummaryPanel } from "./SummaryPanel.jsx";

export function Profile() {
  const { user } = useSession();

  return (
    <>
      <PageHeader title="Profile" />
      <div className="grid-profile">
        <SummaryPanel user={user} />
        <div className="stack">
          <DetailsPanel user={user} />
          <SecurityPanel user={user} />
          <ApiKeysPanel user={user} />
          <AccessPanel user={user} />
        </div>
      </div>
    </>
  );
}
