---
name: tldx
description: A clean devtool page for a domain name CLI, in light and dark.
colors:
  action: "#0069cc"
  action-dark: "#5cb8ff"
  action-fill: "#0069cc"
  action-fill-dark: "#0a99ff"
  action-hover: "#0059ad"
  action-hover-dark: "#3dafff"
  on-action: "#ffffff"
  on-action-dark: "#0b1a28"
  free: "#23791f"
  free-dark: "#a6f22b"
  ground: "#ffffff"
  ground-dark: "#1c1d20"
  surface: "#f5f6f8"
  surface-dark: "#25262a"
  field: "#ffffff"
  field-dark: "#1c1d20"
  line: "#dfe2e7"
  line-dark: "#3a3c42"
  line-strong: "#858c98"
  line-strong-dark: "#7b808b"
  ink: "#17191d"
  ink-dark: "#f1f2f4"
  muted: "#59606c"
  muted-dark: "#a9aeb8"
typography:
  display:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "clamp(2.375rem, 1.5rem + 3.6vw, 4rem)"
    fontWeight: 650
    lineHeight: 1.04
    letterSpacing: "-0.03em"
    fontVariation: "'wdth' 112"
  headline:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "clamp(1.625rem, 1.3rem + 1.4vw, 2.25rem)"
    fontWeight: 650
    lineHeight: 1.12
    letterSpacing: "-0.02em"
    fontVariation: "'wdth' 112"
  title:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "1.0625rem"
    fontWeight: 620
    lineHeight: 1.35
  body:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "1.0625rem"
    fontWeight: 400
    lineHeight: 1.55
  small:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "0.9375rem"
    fontWeight: 400
    lineHeight: 1.55
  label:
    fontFamily: "Mona Sans Variable, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 500
    lineHeight: 1.3
  code:
    fontFamily: "Geist Mono Variable, ui-monospace, monospace"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.7
  name:
    fontFamily: "Geist Mono Variable, ui-monospace, monospace"
    fontSize: "1rem"
    fontWeight: 500
    lineHeight: 1.75
  field:
    fontFamily: "Geist Mono Variable, ui-monospace, monospace"
    fontSize: "1.125rem"
    fontWeight: 500
    lineHeight: 1
rounded:
  control: "0.5rem"
  block: "0.625rem"
  install: "0.75rem"
  panel: "0.875rem"
spacing:
  field-gap: "0.75rem"
  lede-gap: "1rem"
  panel-inset: "1.25rem"
  row-gap: "2rem"
  column-gap: "4rem"
components:
  button-copy-solid:
    backgroundColor: "{colors.action-fill}"
    textColor: "{colors.on-action}"
    rounded: "{rounded.control}"
    padding: "0 0.5rem 0 0.875rem"
    height: "2.25rem"
  button-copy-solid-hover:
    backgroundColor: "{colors.action-hover}"
  button-copy:
    textColor: "{colors.muted}"
    rounded: "{rounded.control}"
    padding: "0 0.5rem"
    size: "2.25rem"
  button-copy-hover:
    textColor: "{colors.ink}"
  input-field:
    backgroundColor: "{colors.field}"
    textColor: "{colors.ink}"
    typography: "{typography.field}"
    rounded: "{rounded.control}"
    padding: "0 0.875rem"
    height: "3rem"
  code-block:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    typography: "{typography.code}"
    rounded: "{rounded.block}"
    padding: "1rem 1.125rem"
  builder-panel:
    backgroundColor: "{colors.ground}"
    rounded: "{rounded.panel}"
  nav-link:
    textColor: "{colors.muted}"
    padding: "0 0.75rem"
    height: "2.75rem"
---

# Design System: tldx

## Overview

**Creative North Star: "Clean devtool, straight"**

This is a familiar devtool page. The ground is white or charcoal, following the system theme. Headings are slightly wide Mona Sans, and domain names and commands are Geist Mono.

The working name builder is the main visual. Everything below it is text, hairline tables and flat code blocks. The page has no illustration or photography.

**Key Characteristics:**
- One blue for actions and focus
- Green reserved for available names
- Flat surfaces divided by 1px lines
- Light and dark values for every color, set with `light-dark()`

## Colors

A cool neutral palette with one blue and one green. In the frontmatter, the plain key is the light value and the `-dark` key is its dark pair. The source tokens are in `src/styles/global.css`.

### Primary
- **Logo Blue** (`action`): links, the focus ring, the input caret and the Reset button.
- **Logo Blue Fill** (`action-fill`, `action-hover`): the solid copy button and the skip link, with `on-action` for their text. In dark, the fill is the blue of the logo frame and its text is near black.

### Secondary
- **Available Green** (`free`): the check beside an available name and "is available" lines in sample output. The dark value is the green of the logo prompt.

### Neutral
- **Ground** (`ground`): page and builder background.
- **Surface** (`surface`): code blocks and the strip behind the builder fields.
- **Field** (`field`): input background, equal to the ground so fields stand out on the surface strip.
- **Line** (`line`): table rules, the builder border and its command divider.
- **Strong Line** (`line-strong`): borders of inputs and the install box, pending dots.
- **Ink** (`ink`): headings, body text, commands and available names.
- **Muted Ink** (`muted`): ledes, nav, labels, taken names and secondary output.

### Named Rules
**The Green Rule.** Green means a name is available. Copy confirmation, buttons and headings do not use it. The logo mark keeps its own green.

**The Status Rule.** Every status has an icon and a text label, visible or for screen readers. Only available has a color; the others use muted ink.

## Typography

**Display Font:** Mona Sans Variable (with system-ui)
**Body Font:** Mona Sans Variable (with system-ui)
**Label/Mono Font:** Geist Mono Variable (with ui-monospace)

**Character:** One sans at two widths. Headings are set at 112% width with tight tracking, and body text is at normal width.

### Hierarchy
- **Display** (`display`): the page heading, at most 15em wide.
- **Headline** (`headline`): section headings.
- **Title** (`title`): subsection headings. Row labels in tables use the same size and weight.
- **Body** (`body`): paragraphs. Ledes are muted and at most 38rem wide. The hero lede is 1.1875rem with a line height of 1.5.
- **Small** (`small`): nav (weight 500), builder status and footer.
- **Label** (`label`): field labels, in sentence case.
- **Code** (`code`): commands, output and inline flags, with ligatures off. The builder command is 0.9375rem and the hero command is 1rem.
- **Name** (`name`) and **Field** (`field`): generated domain names and the text typed to make them.

### Named Rules
**The Mono Rule.** Mono is for text that a person types or tldx prints: names, commands, flags, config and output. Labels, status text and headings are sans.

## Layout

Content sits in one centered, left-aligned column of 70rem with 1.25rem side gutters. Sections are separated by `clamp(5rem, 3.5rem + 6vw, 8rem)` of space with no divider.

Text beside code uses a 5fr / 7fr grid. Tables start with a 9rem label column. The builder has four fields at 1 / 1.4 / 1 / 1.4 and names in three columns.

At 48rem and below, the grids become one column and the fields become two by two. Names fill as many 15rem columns as fit. At 56rem and below, code blocks wrap between words of a command and do not scroll. At 24rem and below, the install box and header nav tighten.

## Elevation & Depth

The system is flat and has no shadows. Depth comes from the surface tone against the ground and from 1px borders.

## Shapes

Corners are gently rounded and grow with the size of the element: controls (0.5rem), code blocks (0.625rem), the install box (0.75rem) and the builder (0.875rem). Tables have horizontal hairlines only, with no outer box. Icons are 16px line drawings with a 1.6 stroke and round caps.

## Components

Focus is a 2px Logo Blue outline with a 2px offset. Hover color changes take 140ms. The shared easing is `cubic-bezier(0.2, 0.8, 0.2, 1)`. Reduced motion removes all animation and transitions, and increased contrast swaps muted for ink and line for strong line.

### Buttons
- **Solid copy:** blue fill with an icon and the word "Copy". It appears once, in the hero install box.
- **Icon copy:** transparent with a muted icon. Hover adds a gray fill and ink icon. It sits at the right of a command.
- **States:** the icon swaps to a check or a cross for 1.6 seconds, and the solid button also shows "Copied" or "Failed". Press scales to 0.96. Disabled is 40% opacity.
- **Touch:** copy buttons grow from 2.25rem to 2.75rem on coarse pointers.
- **Reset:** blue text with no fill, and a surface fill on hover.

### Inputs / Fields
- **Style:** strong line border, field background, mono text, label above.
- **Hover / Focus:** the border turns ink on hover and blue on focus, with a 2px blue outline.
- **Mobile:** height drops from 3rem to 2.75rem and text to 1rem.

### Navigation
Muted text links with no underline that turn ink on hover. Each is 2.75rem tall. The header keeps the same three links on mobile, with no menu. Links in body text are blue and underlined, and the underline thickens from 1px to 2px on hover.

### Code Block
A surface fill with no border or window frame. The command is ink. Output below it is green for available names and muted for the rest.

### Hairline Table
Rows with a 1px line above the first and below each one. The label is weight 620 and the value follows in the next column.

### Name Builder
One bordered panel with fields on a surface strip, then names, status text and the exact command below a line. On load, recorded results settle in place at their recorded timings: a gray dot becomes a check or cross over 320ms and taken names fade to muted. Edited names have not been checked, so they keep the gray dot and ink text.

## Do's and Don'ts

### Do:
- **Do** give every new color a light and a dark value.
- **Do** put a copy button beside any command that is meant to be run as is.
- **Do** keep buttons, fields and nav links at least 2.75rem tall on coarse pointers.
- **Do** break commands between words, using the shared command component.

### Don't:
- **Don't** use green for success messages or decoration.
- **Don't** put code in a fake terminal window.
- **Don't** add shadows. Use the surface tone or a 1px line.
- **Don't** show a check or cross beside a name that has no recorded result.
