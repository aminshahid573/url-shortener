import { Link } from "react-router";
import { describeError } from "../lib/errors";

export function ErrorMessage({ error }: { error: unknown }) {
  const { message, needsKey } = describeError(error);
  return (
    <p className="error" role="alert">
      {message}
      {needsKey && (
        <>
          {" "}
          <Link to="/settings">Add one in Settings</Link>.
        </>
      )}
    </p>
  );
}
