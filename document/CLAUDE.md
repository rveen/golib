# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Run tests
go test -v ./...

# Run a single test
go test -v -run TestPart

# Run benchmarks
go test -bench=. -benchmem

```

## Architecture

This package parses an extended Markdown dialect into an [OGDL](https://github.com/rveen/ogdl) graph, then renders that graph to HTML or structured data.

### Data flow

```
Markdown string
  → block() in markdown.go  (emits events via EventHandler)
  → ogdl.Graph              (built in document.go::New)
  → Html() / Data() / Part()
```

### Key types and files

- **`Document`** (`document.go`) — the public API. Contains `g *ogdl.Graph` (the parsed tree) and `parts *ogdl.Graph` (cached header sections). Main methods: `New`, `Html`, `HtmlWithLinks`, `Data`, `Structure`, `Part`, `CompareStructure`.
- **`blocks.go`** — block-level parser, line based, CommonMark rules for headers (ATX and setext), thematic breaks, paragraphs (what may interrupt them), lists and block quotes. Quotes and list items are containers: their lines are parsed as a sub-document (`subBlocks`) and grafted below the container node.
- **`inline.go`** — `inLine()`: code spans and math (`codeAndMath`, one scan, whichever opens first), backslash escapes, images, links and raw HTML go to placeholders first; then CommonMark emphasis (`*`/`_` delimiter runs, flanking, rule of 3) and `~~strike~~`. `paraInline()` holds code and math, then adds hard line breaks.
- **`markdown.go`** — the dialect's extensions: header attributes, definitions, commands, CSV/TOON/pipe tables, fenced code, data blocks.
- **`html.go`** — walks the OGDL graph and renders each node type to HTML. `headerToHtml`, `listToHtml`, `tableToHtml`, `textToHtml`, `codeToHtml`.
- **`data.go`** — extracts structured data from the graph: headers become hierarchical keys, tables become key-value structures.
- **`normalize.go`** — Unicode normalization and kebab-case conversion for anchor IDs.
- **`escape.go`** — parses OGDL escape sequences embedded in markdown.

### Block node types in the OGDL graph

| Node tag | Markdown element |
|----------|-----------------|
| `!h`     | Header (sub-nodes: level, text, key, type) |
| `!p`     | Paragraph |
| `!hr`    | Thematic break |
| `!q`     | Block quote (children: blocks) |
| `!pre`   | Fenced code block |
| `!ul`    | Unordered list |
| `!ol`    | Ordered list |
| `!li`    | List item (children: blocks); a list may also hold `!start N` (ordered) and `!loose` |
| `!tb`    | Table |
| `!var`   | Variable substitution (disabled: no longer produced or rendered) |
| `!g`     | Embedded OGDL data block |
| `!math`  | Display math block (`$$` … `$$` lines; child: the TeX) |

### Extended markdown syntax

Standard (CommonMark) for headers, `---`/`***`/`___` rules, paragraphs, emphasis, lists (`-` `*` `+` bullets, `1.` `1)` numbered, nesting by the item's content column) and block quotes. Extensions:

- Header attributes: `## Sub {#anchor}`, `### Section {!type}` (ATX and setext); titles `#! Title`, `##! Subtitle`
- Ids/keys are underscore-normalized (`a_b_c`), not GitHub's hyphens: Data() and Part() paths use them
- Task list items: `[ ]` ☐, `[x]` ☒ (no), `[/]` ☑ (yes)
- Definitions: a paragraph starting with `:` in the first column
- Tables: `|` rows, `|---|` separator, `||` for column-header variant
- Commands on their own line, starting a block: `.csv [hrow|hcol|hboth]`, `.bp` (`.var EXPR` is disabled: it evaluated EXPR with the request's whole template context, and is now plain text)
- Inline OGDL data blocks delimited by `{` / `}`
- Math, as Pandoc's `tex_math_dollars`: `$…$` inline (no space after the opening `$` or before the closing one, no digit right after it: `$20 and $30` is text), `$$…$$` display; `\$` is a literal dollar. Emphasis, links and escapes are not looked for inside. Rendered as TeX for a script in the page (Temml, MathJax): `<span class="math inline">\(…\)</span>`, `<span class="math display">\[…\]</span>`, HTML-escaped. A line starting with `$$` whose formula ends with `$$` at the end of a line is a `!math` block, read like a fence (its lines are not Markdown) and rendered `<div class="math display">\[…\]</div>`; closed with text after it, the formula is part of the paragraph; unclosed, it is text
- Table cells are not split at a `|` inside `$…$` or at `\|` (a literal `|`)
- `:`, `.` and `{` start a block only in the first column after a blank line or another block; inside a paragraph they are text

### Notes

- Data() and Structure() look at top-level blocks only (not headers or tables inside quotes or lists).
- There are two rendering styles in `html.go`: an older event-stream iteration approach and a newer OGDL graph traversal. The graph traversal approach is preferred for new work.
