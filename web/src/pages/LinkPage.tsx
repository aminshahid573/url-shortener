import { useState } from "react";
import { Link as RouterLink, useNavigate, useParams } from "react-router";
import { ApiError, api } from "../api/client";
import type { Link } from "../api/types";
import { CopyButton } from "../components/CopyButton";
import { EditLink } from "../components/EditLink";
import { ErrorMessage } from "../components/ErrorMessage";
import { LinkStats } from "../components/LinkStats";
import { QrCode } from "../components/QrCode";
import { StatusBadge } from "../components/StatusBadge";
import { useResource } from "../hooks/useResource";
import { formatDateTime } from "../lib/format";

export function LinkPage() {
  const { code = "" } = useParams();
  const link = useResource(`link:${code}`, (signal) =>
    api.getLink(code, signal),
  );

  if (link.error instanceof ApiError && link.error.status === 404) {
    return (
      <>
        <title>Not found · url-shortener</title>
        <h1>Link not found</h1>
        <p>
          There is no link <span className="mono">{code}</span>, or it belongs
          to another API key. <RouterLink to="/">Back to your links</RouterLink>
        </p>
      </>
    );
  }
  if (link.error !== undefined) return <ErrorMessage error={link.error} />;
  if (!link.data) return <p className="muted">Loading…</p>;

  const l = link.data;
  return (
    <>
      <title>{`${l.code} · url-shortener`}</title>
      <p className="crumbs">
        <RouterLink to="/">Links</RouterLink> /{" "}
        <span className="mono">{l.code}</span>
      </p>
      <h1 className="mono">
        {l.code} <StatusBadge link={l} />
      </h1>
      <LinkDetails link={l} />
      <LinkStats code={l.code} />
      <QrCode code={l.code} />
      <section>
        <h2>Edit</h2>
        {/* Keyed on the data, so the form starts over after every save. */}
        <EditLink key={JSON.stringify(l)} link={l} onSaved={link.reload} />
      </section>
      <DeleteLink code={l.code} />
    </>
  );
}

function LinkDetails({ link }: { link: Link }) {
  return (
    <dl className="details">
      <dt>Short link</dt>
      <dd>
        <a href={link.short_url}>{link.short_url}</a>{" "}
        <CopyButton text={link.short_url} />
      </dd>
      {link.variants ? (
        <>
          <dt>Goes to</dt>
          <dd>
            <ul className="plain">
              {link.variants.map((v) => (
                <li key={v.name}>
                  <span className="mono">{v.name}</span>{" "}
                  <span className="muted">weight {v.weight}</span>{" "}
                  <a className="break" href={v.url} rel="noreferrer">
                    {v.url}
                  </a>
                </li>
              ))}
            </ul>
          </dd>
        </>
      ) : (
        <>
          <dt>Goes to</dt>
          <dd>
            <a className="break" href={link.url} rel="noreferrer">
              {link.url}
            </a>
          </dd>
        </>
      )}
      <dt>Created</dt>
      <dd>{formatDateTime(link.created_at)}</dd>
      <dt>Expires</dt>
      <dd>{link.expires_at ? formatDateTime(link.expires_at) : "never"}</dd>
      {link.disabled_at && (
        <>
          <dt>Disabled</dt>
          <dd>
            {formatDateTime(link.disabled_at)} by an administrator. It does not
            redirect.
          </dd>
        </>
      )}
    </dl>
  );
}

function DeleteLink({ code }: { code: string }) {
  const navigate = useNavigate();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);

  async function remove() {
    if (
      !window.confirm(
        `Delete ${code}? The short link stops working and its stats are deleted.`,
      )
    )
      return;
    setPending(true);
    setError(null);
    try {
      await api.deleteLink(code);
      await navigate("/", { replace: true });
    } catch (err) {
      setError(err);
      setPending(false);
    }
  }

  return (
    <section>
      <h2>Delete</h2>
      <p>
        <button
          type="button"
          className="danger"
          disabled={pending}
          onClick={() => void remove()}
        >
          Delete this link
        </button>
      </p>
      {error !== null && <ErrorMessage error={error} />}
    </section>
  );
}
