# DeployCP v1.4.0 design prototype

The preview uses example data in memory. It has no connection to the Go panel, a Docker engine or any external API. Reload to reset changes. Direct links use hash routes such as `#Website/0` and `#Settings`.

## Local preview

From this folder, run `npm ci` and `npm run build`. Open `dist/index.html` directly in a browser. The file includes the Vue runtime, Inter, Lucide icons and charts. No HTTP server is needed. Use `npm run dev` for development.

Run `npm run check` after building. Set `CHROME` to the local Chrome executable if it differs from the macOS default. Playwright opens a fresh offline browser context at each width and saves screenshots to `dist/review`.

## Review paths

- Switch themes with the sun or moon button. Settings → Appearance also offers system mode and five accent colors.
- Inspect the network chart, change its time range and open a site from the dashboard.
- Use the website actions menu to simulate stopping or restarting a site. Use Deploy to simulate a successful deployment.
- Select New website and try an invalid name, a duplicate domain and a new domain. No DNS or infrastructure changes are made.
- Press Command+K or Ctrl+K to find a site or page. On phones the double chevron next to the current tabs lists all sections.

The secondary pages illustrate navigation and layout only. Server data, deployment history, status changes and settings are simulated. These screens do not replace existing panel routes or imply that omitted functionality will be removed.
