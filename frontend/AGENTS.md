# Frontend AGENTS.md

Priorities here: light and dark that are each designed rather than mixed, no flash on first paint, and short, plain
interface copy. `docs/DESIGN.md`, "Interface decisions", has the reasons. Checks are the ones in the root AGENTS.md;
`pnpm run check` must report 0 errors and 0 warnings.

## Svelte

- Use runes (`$state`, `$derived`, `$effect`, `$props`), not Svelte 4 syntax. Stores are fine for state shared across
  components (see `app/jobsStore.svelte.ts`).
- When a `$derived` depends on both a store and a rune (such as the `mode` prop), read the store with `$` inside the
  `$derived` body. Capturing the rune into a separate store at the top of the script triggers `state_referenced_locally`
  and silently breaks reactivity.
- Derive filtered lists rather than looping with empty `{#if}` branches; Svelte lint warns on them.
- Shared UI (`Loading`, `EmptyState`) lives in `components/`; do not inline `<p>Loading…</p>` per page.
- A new page is registered in `app/types.ts` and in `App.svelte`'s visibility rules.
- Initialize mode and theme from the config before mount, never in `onMount`.

## Theming

- Style only through semantic tokens (`bg-surface`, `text-fg`, `border-border`, `bg-accent`, `text-accent-fg`,
  `bg-success-bg`/`text-success-fg`). Do not use `slate-*`, `bg-blue-*` or `text-white`; after any theme change grep for
  them and expect zero hits.
- A new semantic color needs its variable in both `:root` (dark) and `[data-theme='light']` in `style.css`, then
  `--color-<name>: var(--c-<name>)` under `@theme inline`. Components then use `bg-<name>`.
- Accent buttons route through `--c-accent`, `--c-accent-hover` and `--c-accent-fg`, tuned separately per theme.

## Copy

- Say games for RPCS3 entries, title IDs for Sony identifiers and packages for stored files; reserve .pkg for actual
  filenames and format details.
- Keep control labels short. Activity filters use generic category names, with no platform or service branding.
- Empty states briefly describe the current state and give no workflow guidance unless asked. Initial, loading,
  no-results and failed states stay distinct. Activity empty states name the selected category and end with "yet."
- Empty placeholders render outside content-specific containers, so log styling does not leak into `EmptyState`.
- Pane descriptions explain purpose without internal terms such as reconciliation, jobs, discovery or configured paths.
