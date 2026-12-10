# Internationalization (i18n)

Rill's frontend is localized with [Paraglide JS](https://inlang.com/m/gerre34r/library-inlang-paraglideJs)
(inlang). Translatable strings live in this directory and compile to
tree-shakeable, type-safe message functions consumed by both `web-local`
(Rill Developer) and `web-admin` (Rill Cloud).

## Layout

```
lib/i18n/
├── messages/en.json   # source translations (edit these)
├── project.inlang/    # inlang project config
└── gen/               # compiled message functions (auto-generated, gitignored)
```

- `messages/en.json` is the base locale and the source of truth for keys.
  English is currently the only configured locale; add more by listing them in
  `project.inlang/settings.json` and adding a `messages/{locale}.json` file.
- `gen/` is compiled output. It is gitignored — never edit or import individual
  files by hand other than the documented entry points below.

## Build

```sh
npm run build:i18n        # compile messages/ -> gen/
```

The Vite plugin in both `web-local` and `web-admin` recompiles `gen/` on dev and
build, so you rarely need to run `build:i18n` manually during development.

## Usage

```svelte
<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
</script>

<button>{m.common_cancel()}</button><p>{m.welcome_greeting({ name })}</p>
```

- Import the `m` namespace; call messages as functions.
- Pass interpolation values as a named object: `m.welcome_greeting({ name })`.
- Override the locale per call when needed: `m.common_cancel({}, { locale: "de" })`.

Locale detection is configured per app in each `vite.config.ts`. Both `web-local`
and `web-admin` use `["localStorage", "preferredLanguage", "baseLocale"]`: a
user's explicit choice (persisted by `setLocale`) wins, then the browser's
preferred language, falling back to English. `setLocale` can only persist a
choice through a writable strategy such as `localStorage`; without one, the
reload it triggers falls back to the browser's language.

## Conventions

### Key naming

Use `feature_component_purpose`, lower snake_case, grouped by prefix in
`en.json`:

```jsonc
{
  "common_cancel": "Cancel",
  "common_save": "Save",
  "welcome_greeting": "Welcome, {name}",
  "dashboards_filters_clear_all": "Clear all filters",
}
```

- `common_` — copy reused across features. Reuse an existing `common_` key
  rather than duplicating identical copy.
- Otherwise prefix with the feature directory name.

### Interpolation

Use named placeholders, never string concatenation:

```jsonc
{ "exports_row_count": "Exporting {count} rows" }
```

### Pluralization and variants

Use Paraglide [variants](https://inlang.com/m/gerre34r/library-inlang-paraglideJs/variants)
rather than hand-rolled `count === 1 ? ... : ...` logic.

## Adding or migrating a string

1. Add the key to `messages/en.json` following the naming convention.
2. Replace the literal in code with `m.key()` (or `m.key({ var })`).
3. `npm run build:i18n` (or rely on the Vite plugin in dev).
4. Run `npm run test -w web-common` and `npm run quality`.

## Guard against new hardcoded strings

`scripts/i18n-guard.js` scans explicitly migrated Svelte areas and source files
that import the generated message namespace for hardcoded user-facing strings.
It checks Svelte markup plus common copy-bearing properties in scripts and
TypeScript/JavaScript, and runs in `npm run quality` with `--strict`, making new
findings fatal. Add any migrated leaf components without their own message
import to `MIGRATED_GLOBS`. Suppress an intentional literal with an
`i18n-ignore` comment on the line or the line above it, including a concise
reason for the suppression.
