# The brand of Barq

**برق** means *lightning*. The mark is the first letter of the name, the Arabic **ب**. Its body is the tray of every download sign, the lightning falls into it, and the dot of the letter stays below.

<p>
  <picture><source media="(prefers-color-scheme: dark)" srcset="logo-ar-on-dark.svg"><img src="logo-ar-on-light.svg" alt="برق" height="80"></picture>
  &nbsp;&nbsp;&nbsp;
  <picture><source media="(prefers-color-scheme: dark)" srcset="logo-en-on-dark.svg"><img src="logo-en-on-light.svg" alt="Barq" height="80"></picture>
</p>

## Files

| File | For |
|---|---|
| `icon.svg`, `icon.png` | the program and the stores, from 64 pixels up |
| `icon-small.svg` | the same below 28 pixels: heavier, and without the dot |
| `logo-ar-…`, `logo-en-…` | the icon with the name. `on-dark` and `on-light` say what is behind it |
| `name-ar-…`, `name-en-…` | the name alone |
| `mark-…` | the letter alone. `mark-one-colour.svg` is for stamps and engraving |
| `social.png` | the preview that GitHub and others show for a link (1280 × 640) |

`go run ./cmd/mkicon` draws the icons and marks again from the numbers in its source.

## Colours

The world of Barq is an evening storm. There is one light in it, and it is kept for things that move and for the one main action.

| Name | Dark | Light |
|---|---|---|
| Sky, the ground | `#1b2230` | `#e8ecf2` |
| Cloud, what lies on it | `#222b3b` | `#f3f5f9` |
| Ink, text and the letter | `#e9edf5` | `#1b2333` |
| Bolt | `#ffc940` | `#f5b81c` |
| Rain, quiet lines | `#6c80a4` | `#8ba0c4` |

Text on the bolt's yellow is `#2a1f00`. Yellow text on a light ground is too pale to read: use `#7d5500`.

## Type

Text is Segoe UI. Numbers, and headings in Latin letters, are Bahnschrift. Both come with Windows. The names in the logo are drawn, not typed.

## Please

- Keep a quarter of the icon's width free on every side.
- Next to the name, show the letter on its tile. Bare, it reads as one more letter of the word.
- Don't turn it, stretch it, give it other colours or put the light version on a light ground.
- The code of Barq is free under the GPL, its name and logo are not. You may use them to write about Barq or to link to it. A changed version needs its own name and icon.
