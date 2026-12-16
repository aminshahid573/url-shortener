import type { RouteObject } from "react-router";
import { Layout } from "./components/Layout";
import { BatchPage } from "./pages/BatchPage";
import { LinkPage } from "./pages/LinkPage";
import { LinksPage } from "./pages/LinksPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { RouteError } from "./pages/RouteError";
import { SettingsPage } from "./pages/SettingsPage";

export const routes: RouteObject[] = [
  {
    path: "/",
    element: <Layout />,
    errorElement: <RouteError />,
    children: [
      { index: true, element: <LinksPage /> },
      { path: "links/:code", element: <LinkPage /> },
      { path: "batch", element: <BatchPage /> },
      { path: "settings", element: <SettingsPage /> },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
];
