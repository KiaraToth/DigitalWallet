import { createContext, useContext, useEffect, useMemo, useState } from "react";

import { api, whenSignedOut } from "./api.js";

const SessionContext = createContext(null);

export function SessionProvider({ children }) {
  const [user, setUser] = useState(undefined);

  useEffect(() => {
    whenSignedOut(() => setUser(null));
    api("GET", "/me")
      .then(setUser)
      .catch(() => setUser(null));

    const refresh = () => api("GET", "/me").then(setUser, () => {});
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, []);

  const session = useMemo(
    () => ({
      user,
      setUser,
      signIn: async (email, password, remember) => setUser(await api("POST", "/sign-in", { email, password, remember })),
      signUp: async (form) => setUser(await api("POST", "/sign-up", form)),
      signOut: async () => {
        try {
          await api("POST", "/sign-out");
        } finally {
          setUser(null);
        }
      },
    }),
    [user],
  );

  return <SessionContext value={session}>{children}</SessionContext>;
}

export function useSession() {
  return useContext(SessionContext);
}
