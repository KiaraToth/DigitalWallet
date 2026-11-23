import { useCallback, useEffect, useState } from "react";

export function useForm(initial) {
  const [values, setValues] = useState(initial);
  const field = (name) => ({
    name,
    value: values[name],
    onChange: (event) => setValues((current) => ({ ...current, [name]: event.target.value })),
  });
  return [values, field, setValues];
}

export function useAction() {
  const [state, setState] = useState({ busy: false, error: "", done: "" });

  async function run(action, doneMessage = "") {
    setState({ busy: true, error: "", done: "" });
    try {
      const message = await action();
      setState({ busy: false, error: "", done: typeof message === "string" ? message : doneMessage });
    } catch (error) {
      setState({ busy: false, error: error.message, done: "" });
    }
  }

  return [state, run];
}

export function useData(load) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");

  const reload = useCallback(async () => {
    try {
      setData(await load());
      setError("");
    } catch (failure) {
      setError(failure.message);
    }
  }, [load]);

  useEffect(() => {
    reload();
  }, [reload]);

  return { data, error, reload };
}
