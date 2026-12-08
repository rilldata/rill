---
title: Translations
description: Translate the display names and descriptions of metrics views and dashboards into your viewers' languages
sidebar_label: Translations
sidebar_position: 48
---

## Overview

Translations show the display names and descriptions of metrics views, their dimensions and measures, and dashboards in each viewer's language.
You write the user-facing text once with a message key, and add the translated messages for each language in a JSON file.

Rill applies the translation for the viewer's language in Rill Developer, Rill Cloud, embedded dashboards and the AI analyst.
Viewers whose language has no translation see the default text.

## Add translations

A translation is a JSON file at `locales/<locale>.json` that maps message keys to translated text, where the locale is a language tag such as `es` or `pt-BR`:

```json
// locales/es.json
{
  "bids": "Pujas",
  "avg_bid_floor": "Precio mínimo medio",
  "avg_bid_floor_description": "El precio mínimo medio de las pujas"
}
```

Each file must contain a single JSON object of string messages; nested objects are not supported.

## Translate fields

Call the `t` function with a message key and a default in a translatable field:

```yaml
# metrics/bids.yaml
type: metrics_view
version: 1
model: bids
display_name: '{{ t "bids" "Bids" }}'
measures:
  - name: avg_bid_floor
    expression: AVG(bid_floor)
    display_name: '{{ t "avg_bid_floor" "Avg Bid Floor" }}'
    description: '{{ t "avg_bid_floor_description" "The average bid floor" }}'
```

`t` returns the message for the key in the viewer's language, or the default if the translation doesn't have the key.
The default is optional; without one, `t` falls back to the key itself.

These fields are translatable:

- `display_name` and `description` of [metrics views](/reference/project-files/metrics-views), and of their dimensions and measures
- `display_name` and `description` of [explore dashboards](/reference/project-files/explore-dashboards)
- `display_name` of [canvas dashboards](/reference/project-files/canvas-dashboards)

A field is only treated as a template if it calls `t`.
Other text, including text with `{{ }}` that doesn't call `t`, is shown as is.
Alongside `t`, the fields support [Sprig](http://masterminds.github.io/sprig/) functions such as `upper`, but not functions that depend on the environment, the time or randomness.

In Rill Developer, the visual metrics editor shows a translatable field's default text, and lets you edit its key and default.

## How the language is picked

Rill uses the language a viewer picked in Rill's language menu, or else their browser's preferred language.
For a regional language such as `pt-BR`, Rill falls back to the translation for the base language (`pt`) for keys the regional translation doesn't have.

:::warning Limited to the languages of Rill's interface
For now, Rill only picks a viewer's language among the languages its own interface supports: English (`en`), Spanish (`es`) and Korean (`ko`).
Viewers whose preferred language is another one see the English interface and the default text,
so translations for other languages, such as `locales/fr.json` or `locales/pt-BR.json`, are not shown to viewers yet.
:::
