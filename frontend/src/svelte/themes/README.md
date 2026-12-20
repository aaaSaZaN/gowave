# Community themes

To include a community submission in the panel, copy the JSON file from
**Color palette → Export → Download** into this directory. Give the file a
stable name such as `aurora-dark.json`. Keep the submitted `name` and `author`
after checking the credit with the contributor. The placeholder `XXX` means
that the author field was left blank. Credits are self-reported.

Each file describes one mode. Use a second file for a light or dark companion.
The name must be unique within its mode among bundled themes. Version 1 stores
a built-in preset ID and only its HEX overrides. The file may be up to 16 KiB.
Code editors follow the page background by default. The original Gowave light
theme keeps its white editor. Set `colors.editorBackground` to a six-digit HEX
color to override the editor, line number gutter and minimap together.

```json
{
  "version": 1,
  "name": "Aurora",
  "author": "XXX",
  "scheme": "dark",
  "preset": "midnight",
  "colors": { "cyan": "#54e2c3", "snowfall": "#d3f0ff" }
}
```

Run `just test-frontend` from the repository root to check all submissions.
Vite includes the files at build time. They appear in **Community themes**
for the corresponding mode. Changes to a bundled theme stay local and can
be saved under a new name. Importing a file in the browser only adds it to
that browser's collection after the user selects **Save**.
