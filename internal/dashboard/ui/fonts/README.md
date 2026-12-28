# Fonts

IBM Plex Sans, variable, latin range: the whole interface.

| File | Family | Weights | Size |
|---|---|---|---|
| `ibm-plex-sans-latin-var.woff2` | IBM Plex Sans | 100–700 | 45 KB |

One file covers every weight the stylesheets ask for. The latin `unicode-range` in `tokens.css`
keeps the fallback stack for other scripts.

Licence: SIL Open Font License 1.1, text in `LICENSE-IBMPlexSans.txt`. It comes unmodified from
`@fontsource-variable/ibm-plex-sans` 5.3.1 (the `latin-wght-normal` file), upstream `IBM/plex`.

Served by `internal/dashboard/handler.go` under `/fonts/`, cached for a week
(`immutable`), and the CSP is `font-src 'self'`, so nothing here may load from a CDN —
that is also why the files are vendored: the dashboard renders identically on an
air-gapped cluster.

Icons are **not** fonts: every glyph in the UI is a Material icon SVG (Apache 2.0,
`icons/LICENSE`) served under `/assets/icons/` and drawn as a mask over currentColor,
one `.i-NAME` line per glyph in `icons.css` (`TestDashboardIconsResolve` keeps the set in
step). The dashboard used a JetBrains Mono Nerd Font subset before, which forced a
monospace UI and could render a tofu box for a glyph outside the subset.
