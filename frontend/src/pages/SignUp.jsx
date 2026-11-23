import { Link } from "react-router";

import { Feedback, Field } from "../components/ui.jsx";
import { useAction, useForm } from "../hooks.js";
import { useSession } from "../session.jsx";

export function SignUp() {
  const { signUp } = useSession();
  const [form, field] = useForm({ name: "", tag: "", email: "", password: "" });
  const [state, run] = useAction();

  function submit(event) {
    event.preventDefault();
    run(() => signUp(form));
  }

  return (
    <form onSubmit={submit}>
      <h1 className="title">Create account</h1>
      <Field label="Name">
        <input autoComplete="name" required {...field("name")} />
      </Field>
      <Field label="Usertag">
        <input autoComplete="username" required {...field("tag")} />
      </Field>
      <Field label="Email">
        <input type="email" autoComplete="email" required {...field("email")} />
      </Field>
      <Field label="Password">
        <input type="password" autoComplete="new-password" minLength={8} maxLength={72} required {...field("password")} />
      </Field>
      <Feedback state={state} />
      <button className="btn primary cut block" disabled={state.busy}>
        Create account
      </button>
      <Link to="/sign-in" className="small">
        Sign in instead
      </Link>
    </form>
  );
}
