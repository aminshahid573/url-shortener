import { Link, NavLink, Outlet } from "react-router";
import { ServerStatus } from "./ServerStatus";

export function Layout() {
  return (
    <div className="shell">
      <header className="top">
        <Link to="/" className="brand">
          url-shortener
        </Link>
        <nav>
          <NavLink to="/" end>
            Links
          </NavLink>
          <NavLink to="/batch">Batch</NavLink>
          <NavLink to="/settings">Settings</NavLink>
        </nav>
        <ServerStatus />
      </header>
      <main>
        <Outlet />
      </main>
      <footer>
        <a href="/api/v1/openapi.yaml">API reference</a>
        <a href="https://github.com/aminshahid573/url-shortener">Source</a>
      </footer>
    </div>
  );
}
