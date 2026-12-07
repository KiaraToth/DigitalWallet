import { useState } from "react";
import { Link } from "react-router";

import { Feedback, Field } from "../components/ui.jsx";
import { useAction, useForm } from "../hooks.js";
import { useSession } from "../session.jsx";

export function SignIn() {
  const { signIn } = useSession();
  const [form, field] = useForm({ email: "", password: "" });
  const [remember, setRemember] = useState(false);
  const [state, run] = useAction();

  function submit(event) {
    event.preventDefault();
    run(() => signIn(form.email, form.password, remember));
  }

  return (
    <form onSubmit={submit}>
      <h1 className="title">Sign in</h1>
      <Field label="Email">
        <input type="email" autoComplete="email" required {...field("email")} />
      </Field>
      <Field label="Password">
        <input type="password" autoComplete="current-password" required {...field("password")} />
      </Field>
      <label className="check">
        <input type="checkbox" checked={remember} onChange={(event) => setRemember(event.target.checked)} />
        Remember me
      </label>
      <Feedback state={state} />
      <button className="btn primary cut block" disabled={state.busy}>
        Sign in
      </button>
      <Link to="/sign-up" className="small">
        Create an account
      </Link>
    </form>
  );
}
