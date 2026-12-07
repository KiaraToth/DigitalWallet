import { Navigate, Outlet, Route, Routes } from "react-router";

import { AuthLayout } from "./components/AuthLayout.jsx";
import { Shell } from "./components/Shell.jsx";
import { Dashboard } from "./pages/dashboard/Dashboard.jsx";
import { DecisionsPage } from "./pages/DecisionsPage.jsx";
import { HealthPage } from "./pages/HealthPage.jsx";
import { HoldsPage } from "./pages/HoldsPage.jsx";
import { Profile } from "./pages/profile/Profile.jsx";
import { RulesPage } from "./pages/rules/RulesPage.jsx";
import { SignIn } from "./pages/SignIn.jsx";
import { SignUp } from "./pages/SignUp.jsx";
import { useSession } from "./session.jsx";

export function App() {
  const { user } = useSession();
  if (user === undefined) return null;

  return (
    <Routes>
      <Route element={user ? <Navigate to="/" replace /> : <AuthLayout />}>
        <Route path="/sign-in" element={<SignIn />} />
        <Route path="/sign-up" element={<SignUp />} />
      </Route>
      <Route element={user ? <Shell /> : <Navigate to="/sign-in" replace />}>
        <Route path="/" element={<Dashboard />} />
        <Route path="/profile" element={<Profile />} />
        <Route element={user?.is_admin ? <Outlet /> : <Navigate to="/" replace />}>
          <Route path="/rules" element={<RulesPage />} />
          <Route path="/holds" element={<HoldsPage />} />
          <Route path="/decisions" element={<DecisionsPage />} />
          <Route path="/health" element={<HealthPage />} />
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
