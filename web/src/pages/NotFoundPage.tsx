import { Link } from "react-router";

export function NotFoundPage() {
  return (
    <>
      <title>Not found · url-shortener</title>
      <h1>Page not found</h1>
      <p>
        <Link to="/">Back to your links</Link>
      </p>
    </>
  );
}
