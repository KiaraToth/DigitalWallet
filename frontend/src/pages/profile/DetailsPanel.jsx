import { api } from "../../api.js";
import { Feedback, Field, Panel } from "../../components/ui.jsx";
import { useAction, useForm } from "../../hooks.js";
import { useSession } from "../../session.jsx";

const timeZones = Intl.supportedValuesOf("timeZone");

export function DetailsPanel({ user }) {
  const { setUser } = useSession();
  const [form, field] = useForm({ name: user.name, email: user.email, time_zone: user.time_zone });
  const [state, run] = useAction();

  function submit(event) {
    event.preventDefault();
    run(async () => setUser(await api("PUT", "/me", form)), "Profile saved.");
  }

  return (
    <Panel title="Profile details">
      <form onSubmit={submit}>
        <div className="panel-body form-grid">
          <Field label="Name">
            <input required {...field("name")} />
          </Field>
          <Field label="Email">
            <input type="email" required {...field("email")} />
          </Field>
          <Field label="Time zone">
            <select {...field("time_zone")}>
              {[...new Set(["UTC", ...timeZones])].map((zone) => (
                <option key={zone}>{zone}</option>
              ))}
            </select>
          </Field>
        </div>
        <div className="panel-foot">
          <Feedback state={state} />
          <button className="btn primary cut" disabled={state.busy}>
            Save profile
          </button>
        </div>
      </form>
    </Panel>
  );
}
