import { useState } from "react";
import { CreateLinkForm } from "../components/CreateLinkForm";
import { LinkList } from "../components/LinkList";

export function LinksPage() {
  // Remounting the list after a create reloads it from the first page.
  const [listKey, setListKey] = useState(0);

  return (
    <>
      <title>Links · url-shortener</title>
      <h1>Shorten a link</h1>
      <CreateLinkForm
        onCreated={() => {
          setListKey((k) => k + 1);
        }}
      />
      <h2>Your links</h2>
      <LinkList key={listKey} />
    </>
  );
}
