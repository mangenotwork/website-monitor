# Website Monitor UI Redesign Spec (v1, draft pending finalization)

[简体中文](./ui-redesign-spec.md) | **English**

> Companion prototype: `design/ui-prototype.html` (single file, opens offline, switchable accent color and density)
> Scope: all pages of the master admin console; excludes the monitor client (no UI).

---

## 1. Design goals

| Goal | Concrete approach |
|---|---|
| Tool-like feel | Information density first, 13px base font size, table row height 44px, all numbers and URLs monospaced |
| Minimal | Neutral gray + a single accent color; layers separated by 1px strokes and background differences, no shadows and no large color blocks |
| Few interruptions | Site details and alert details move to a right-side drawer; context stays on the page |
| Scannable | Status uses a dot + short text; actions converge to "primary action + ···"; bulk actions float up |
| Consistency | One set of page header, toolbar, table, form, empty state and Toast components |

Main problems in the current version: dark top bar + light gray sidebar feel disjointed; card hover shadows are too heavy; the 8 icon buttons on each row have no primary/secondary ordering; tables and modals carry too much information; the navigation mixes the Dashboard (面板) and the site list together.

---

## 2. Visual system

### Color

| Token | Value | Usage |
|---|---|---|
| `--bg-app` | `#F6F6F7` | Page background |
| `--bg-surface` | `#FFFFFF` | Panels, tables, drawers |
| `--bg-subtle` | `#FAFAFA` | Hover, secondary blocks, code background |
| `--bg-active` | `#EFEFF1` | Navigation selection, bulk action bar |
| `--border` | `#E7E7EA` | 1px dividers |
| `--border-strong` | `#D6D6DB` | Input fields, secondary button borders |
| `--text` | `#18181B` | Primary text |
| `--text-2` | `#5B5B66` | Secondary text, table headers |
| `--text-3` | `#93939E` | Weak text, times, placeholders |
| `--accent` | `#4F46E5` | Primary buttons, selected states, charts |
| `--ok / warn / danger` | `#15803D / #B45309 / #C02626` | Status semantics |

Three switchable accent colors:
- **Indigo `#4F46E5`** (default, strong product feel)
- **Teal `#0F766E`** (ops/monitoring feel, closer to the "online" semantics)
- **Graphite `#27272A`** (nearly monochrome, the most restrained)

Rule: only one accent color per screen; status colors appear only on dots, text and 20px small tags; large areas of color are forbidden.

### Typography

- Body text: `-apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei"`
- Data: `ui-monospace, "SF Mono", Consolas`, used for domain names, URLs, IPs, ms, status codes and times
- Hierarchy: page title 20/500 · block title 14/500 · body 13/400 · auxiliary 12/400 · table header 11.5/500 · extra small 10.5 mono
- Chinese minimum 12px; 10.5px is only for pure numbers/times, never for Chinese

### Spacing and shape

- 8pt grid: 4 / 8 / 12 / 16 / 24 / 32
- Control height 30px (26px for the small size); table row 44px, 36px in compact mode
- Corner radius: controls 6px, panels 10px, drawers/modals 12px
- Shadows are only used for floating layers (drawers, modals, Toast)

---

## 3. Information architecture adjustments

```
Monitoring (监测)   Dashboard (面板)         Overview: KPI → site table → alerts/probes sidebar
                    Sites (站点)             Full list: search / status filter / bulk actions / detail drawer   ← new dedicated page
                    Alerts (报警)            Unread first / type filter / detail drawer
Debug (调试)        Requester (请求器)
                    API testing / stress testing / penetration testing (to be built; navigation placeholder retained)
Tools (工具)        Online tools (在线工具)  Tool navigation on the left + workspace on the right (no more one modal per tool)
                    Probes (探针)            Node online status and onboarding command   ← renamed from Monitors (监测器)
System (系统)       Design specs (设计规范)  This page, only present during the design-draft stage
```

Reason for the rename: the page currently called Monitors (监测器) shows probe nodes, while the list of websites actually being monitored is crammed into the Dashboard (面板); the two concepts are easily confused. After splitting into **Sites (站点)** (the monitored objects) and **Probes (探针)** (the nodes that perform the monitoring), the navigation semantics become unambiguous.

---

## 4. Page transformation comparison

| Page | Current | After redesign | Key interaction changes |
|---|---|---|---|
| Dashboard (面板) | 4 large buttons + 2 cards + large table | 4 KPIs + site table + alerts/probes sidebar | Row click opens details; actions converge; KPIs let you judge health at a glance |
| Sites (站点) | No dedicated page, mixed into the Dashboard | Dedicated list + filters + bulk actions | Bulk bar floats up after multi-select; rows keep only "Details" + "···" |
| Probes (探针) | Table + "Monitor List Info" placeholder copy | Node table + online status + onboarding command | Heartbeat time and offline duration are visible; onboarding steps are inlined |
| Alerts (报警) | 11-column table + 3 buttons | Filters + unread dots + detail drawer | Row click shows the full context; mark-as-read/delete inside the drawer |
| Tools (工具) | 8 cards, each popping a Modal | Navigation on the left + workspace on the right, results inline | Query results stay on the page; history chips can be revisited |
| Requester (请求器) | Three columns + plenty of modals | History tree + request builder + three-part response | Method/URL always in the top bar; response status code highlighted |
| Create monitoring (创建监测) | 3-step modal (Next ×2) | Single-page sectioned form + optional advanced section | Fill it in on one screen; advanced items collapsed, non-intrusive by default |

---

## 5. Interaction design checklist

**Already reflected in the prototype**
1. Sidebar grouping (Monitoring (监测) / Debug (调试) / Tools (工具) / System (系统)), the current item highlighted + a 2px indicator bar on its left.
2. Persistent top bar: breadcrumbs, global search (`/` to focus), online probe count, unread alerts, accent color switch, density switch.
3. Table rows are clickable in full → right-side drawer; `Esc` closes it; clicking the overlay closes it.
4. Row actions = "Details" + "···"; the copy domain button appears only on hover.
5. Site multi-select → a bulk bar floats up (selected count / pause / delete / cancel).
6. Tool page results inline + recent query chips.
7. Create monitoring: single page with sections, advanced items collapsed and expanded.
8. The alert detail drawer gives a "network environment" judgement (control group and Ping normal → the target site is the problem).
9. Unified Toast (bottom right, 2.2s, dark); unified empty state (icon + one-line explanation + primary action).
10. Two densities, compact and comfortable, suited to small-screen laptops.

**Suggested follow-up iterations (needs backend support)**
11. Global search that really searches across sites/alerts/tools (currently only a front-end hint).
12. Deep link: `/sites?host=<hostID>` opens the detail drawer directly, convenient for sharing a location.
13. Bulk pause/delete APIs; site tags and groups.
14. Edit monitoring points/thresholds directly in the drawer (PATCH) instead of jumping to the settings page.
15. Chart time range switching (24h / 7d / 30d) tied to the threshold lines.

---

## 6. Implementation mapping (to be followed after the spec is finalized)

**Pure front end, zero backend changes**
- Add `master/static/css/theme.css`: the design tokens from section 2 of this document + component styles (it can wholesale replace the layout parts of the existing `page.css`).
- Rewrite `views/public/__start__.html` (fonts, meta, importing theme.css).
- Rewrite `views/public/__header__.html` (top bar) and `__menu__.html` (sidebar).
- Rework `views/page/home.html`, `monitor.html` (→ Probes (探针)), `alert.html`, `tool.html`, `requester.html`, `login.html`.
- Add `views/section/site_drawer.html`, `alert_drawer.html`; `add_host_modal.html` becomes a single-page sectioned form.
- In `static/js/public.js` add `UI.drawer / UI.toast / UI.confirm / UI.skeleton`, plus unified Ajax error prompts.
- Icons keep using the `SVG` FuncMap from `routers/svg.go`; fill in the missing 8~10 line icons (search / plus / more / copy / edit / pause / trash / chevron / server / activity).

**Requires new routes or APIs**
- `/sites` dedicated page: reuse `/api/website/list`; only a new page route is added.
- Bulk actions, global search, deep-link parameters: new APIs or query parameters are needed; suggest deferring them to the next iteration.

**Compatibility notes**
- The Go template delimiters are still `{[ ]}`, which do not conflict with Vue's `{{ }}`; leave them unchanged.
- Bootstrap 5 currently handles Modal/Toast/grid. Strategy: **keep Bootstrap JS and the grid, and let theme.css own all visuals**; no build tooling is introduced; keep using CDN + local static assets.
- The sidebar/navbar/box styles in the existing `page.css` need to be cleaned up, otherwise they will override the new components.
- Do not use magic values like `calc(100vh - 468px)` for table scroll heights anymore; switch to a flex layout + `min-height:0`.

---

## 7. Three things awaiting your final decision

1. **Accent color**: Indigo / Teal / Graphite (switchable live at the top right of the prototype).
2. **Navigation rename and page split**: whether to accept "Monitors (监测器) → Probes (探针)" and add a dedicated Sites page.
3. **Creation flow**: whether to accept changing from a 3-step wizard to a single-page sectioned form (advanced items collapsed).

Once confirmed, I will change the code directly per section 6: first the three screens "theme + layout skeleton + Dashboard (面板)/Sites (站点)/Alerts (报警)", then tools and the requester.
