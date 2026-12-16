# Site art: the dice and the favicon

Where the site's die images come from, and how the colours are made. The owner made every image here; use them as they are (only resizing or a format change where a browser needs one).

## The yellow d20

- `cmd/server/data/site_assets/d20.webp`: the plain yellow d20, 96 × 96. It is the stand-in picture wherever a GM or a character has no portrait, and the d20 a roll card shows when it can't show a face.
- `cmd/server/data/site_assets/d20-1.webp` … `d20-20.webp`: the same die with each face up. Roll cards show the face rolled (`d20_face_2024.go`).

## The favicon (Dec 10, 2026)

The favicon is the yellow d20 (owner, Dec 10):

- `cmd/server/data/site_assets/favicon.png`: `d20.webp` saved as PNG, the same 96 × 96 pixels, unchanged.
- `cmd/server/data/site_assets/favicon.ico`: the same image at 16, 32 and 48 px, for browsers that ask for `/favicon.ico`.
- Pages link `/assets/favicon.png` (`site_layout_2024.go`). `/favicon.ico` serves the ICO (`handleFavicon`, `web_pages.go`). The old address `/favicon.svg` redirects to the PNG.

## The red d20

The owner made the red die in Photoshop from the yellow one, with **Image > Adjustments > Hue/Saturation** (Master):

| Setting | Value |
|---|---|
| Hue | −43 |
| Saturation | +15 |
| Lightness | +7 |

Any other die colour is made the same way: start from the yellow die and record the three Hue/Saturation values here.

**Open question (Dec 10):** can the site make the coloured dice in code from the yellow set, so only one set of images is stored? the coder's first try (a reimplementation of Photoshop's Hue/Saturation applied to `d20.webp`) came out lighter and pinker than the owner's red die. That needs calibrating against the owner's own red file before it can replace it.

**For later (owner, Dec 10):** two d20 images aren't needed. `d20.webp` (the plain die) and `d20-20.webp` (the 20 face) look nearly the same. `d20.webp` is the one to remove: it breaks the `d20-N` naming of the face set. Point its uses (the portrait stand-in, the roll card's unreadable die, the favicon) at `d20-20.webp`.
