import { useState } from "react";
import { Link as RouterLink } from "react-router";
import { api } from "../api/client";
import type { LinkPage } from "../api/types";
import { useResource } from "../hooks/useResource";
import { timeAgo } from "../lib/format";
import { ErrorMessage } from "./ErrorMessage";
import { StatusBadge } from "./StatusBadge";

/** Your links, newest first, a page at a time. */
export function LinkList() {
  const first = useResource("links", (signal) =>
    api.listLinks(undefined, signal),
  );
  const [more, setMore] = useState<LinkPage[]>([]);
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState<unknown>(null);

  if (first.error) return <ErrorMessage error={first.error} />;
  if (!first.data) return <p className="muted">Loading…</p>;

  const links = [first.data, ...more].flatMap((page) => page.links);
  const next = (more.at(-1) ?? first.data).next_cursor;

  async function loadMore(cursor: string) {
    setLoadingMore(true);
    setMoreError(null);
    try {
      const page = await api.listLinks(cursor);
      setMore((pages) => [...pages, page]);
    } catch (err) {
      setMoreError(err);
    } finally {
      setLoadingMore(false);
    }
  }

  if (links.length === 0)
    return <p className="muted">No links yet. Shorten one above.</p>;

  return (
    <>
      <table className="links">
        <thead>
          <tr>
            <th>Code</th>
            <th>Goes to</th>
            <th>Created</th>
          </tr>
        </thead>
        <tbody>
          {links.map((link) => (
            <tr key={link.code}>
              <td>
                <RouterLink className="mono" to={`/links/${link.code}`}>
                  {link.code}
                </RouterLink>{" "}
                <StatusBadge link={link} />
              </td>
              <td className="truncate">
                {link.variants ? (
                  <span className="muted">
                    split between {link.variants.length} URLs
                  </span>
                ) : (
                  link.url
                )}
              </td>
              <td className="muted nowrap" title={link.created_at}>
                {timeAgo(link.created_at)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {moreError !== null && <ErrorMessage error={moreError} />}
      {next && (
        <button
          type="button"
          className="quiet"
          disabled={loadingMore}
          onClick={() => void loadMore(next)}
        >
          {loadingMore ? "Loading…" : "Load more"}
        </button>
      )}
    </>
  );
}
