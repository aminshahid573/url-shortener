import { Link, useRouteError } from "react-router";

/** Shown when rendering a page throws, instead of a blank screen. */
export function RouteError() {
  const error = useRouteError();
  console.error(error);
  return (
    <div className="shell">
      <h1>Something broke</h1>
      <p>
        The page hit an unexpected error. <Link to="/">Start over</Link>
      </p>
    </div>
  );
}
