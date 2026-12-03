# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0

"""Contrast of the glass looks (spec 108, FR-005), measured, not hoped.

For each theme and glass look: the canvas's darkest and brightest places (the plain canvas and the
centre of each shape of colour, at the look's strength), the glass ground over each of them, and
the contrast of every text colour against the worst of those grounds. Colours are composited and
mixed as the browser does for color-mix(in srgb) and alpha: linearly in gamma-encoded sRGB.
Contrast is WCAG 2's, from relative luminance. Run: python3 contrast.py > contrast-table.txt
"""

THEMES = {
    "light": dict(
        bg="#d6d7d5", panel="#f3f3f2", raised="#fafaf9", line="#c6c7c4", muted="#565a5e", text="#222426", strong="#0e0f10",
        crit="#bd2631", high="#b84a00", med="#876400", low="#3b65a8", up="#276d45", maint="#5a45c8",
        s1="#3475c4", s2="#af4d80", s4="#825eb9", s6="#00896c",
        bar="#2a2c2f", bar_fg="#ececeb", bar_muted="#b9bcc0", bar_glass=("#2a2c2f", 0.86),
        glass=("#ffffff", 0.64), glass_head=("#ffffff", 0.80),
        # the shapes of colour: tints of the series toward white, opaque at their centre
        glows=[("s1", 0.30, "#ffffff", 1.0), ("s6", 0.30, "#ffffff", 1.0), ("s2", 0.26, "#ffffff", 1.0)],
    ),
    "dark": dict(
        bg="#131416", panel="#2a2d30", raised="#35383c", line="#3a3d42", muted="#a2a6ab", text="#e2e3e5", strong="#f5f5f4",
        crit="#f87b7e", high="#f58a38", med="#f2c230", low="#7ea6da", up="#63b486", maint="#aba2e6",
        s1="#5294e6", s2="#d06b9e", s4="#a07cdb", s6="#12a7a7",
        bar="#08090a", bar_fg="#ececeb", bar_muted="#8f9297", bar_glass=("#08090a", 0.86),
        glass=("#2a2d30", 0.56), glass_head=("#35383c", 0.66),
        # the shapes of colour: the series over transparent
        glows=[("s1", 0.30, None, 0.30), ("s6", 0.26, None, 0.26), ("s2", 0.22, None, 0.22)],
    ),
}
# How strong the canvas's shapes are in each look (Glass A draws them at 55%).
LOOKS = {"glass-a": 0.55, "glass-b": 1.0}


def rgb(h):
    h = h.lstrip("#")
    return tuple(int(h[i : i + 2], 16) for i in (0, 2, 4))


def over(top, alpha, under):
    return tuple(a * alpha + b * (1 - alpha) for a, b in zip(top, under))


def mix(a, pa, b):
    return tuple(x * pa + y * (1 - pa) for x, y in zip(a, b))


def lum(c):
    def ch(v):
        v /= 255
        return v / 12.92 if v <= 0.04045 else ((v + 0.055) / 1.055) ** 2.4

    r, g, b = (ch(v) for v in c)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def ratio(a, b):
    la, lb = lum(a), lum(b)
    return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)


def hexs(c):
    return "#" + "".join(f"{round(v):02x}" for v in c)


def places(t, strength):
    """The canvas behind the glass: the plain canvas and the centre of each shape of colour."""
    bg = rgb(t["bg"])
    out = [("canvas", bg)]
    for name, pct, toward, alpha in t["glows"]:
        col = mix(rgb(t[name]), pct, rgb(toward)) if toward else rgb(t[name])
        out.append((f"{name} shape", over(col, alpha * strength, bg)))
    return out


def worst(fg, grounds):
    return min((ratio(fg, g), n) for n, g in grounds)


def main():
    for theme, t in THEMES.items():
        for look, strength in LOOKS.items():
            canvas = places(t, strength)
            glass = [(n, over(rgb(t["glass"][0]), t["glass"][1], c)) for n, c in canvas]
            print(f"## {theme}, {look}")
            print()
            print("Canvas places: " + ", ".join(f"{n} {hexs(c)}" for n, c in canvas))
            print("Glass ground over them: " + ", ".join(f"{hexs(c)}" for _, c in glass))
            print()
            print("| Text | On | Worst ratio | Where |")
            print("|---|---|---|---|")
            rows = []
            for name in ("strong", "text", "muted"):
                rows.append((name, "glass", *worst(rgb(t[name]), glass)))
                rows.append((name, "canvas", *worst(rgb(t[name]), canvas)))
            if look == "glass-a":
                heads = [(n, over(rgb(t["glass_head"][0]), t["glass_head"][1], g)) for n, g in glass]
                rows.append(("muted", "heading row", *worst(rgb(t["muted"]), heads)))
                rows.append(("strong", "heading row", *worst(rgb(t["strong"]), heads)))
            for name in ("crit", "high", "med", "low", "up", "maint"):
                rows.append((f"--{name} word", "glass", *worst(rgb(t[name]), glass)))
            # marks: the tone's word over the tone's 13% tint over the glass
            for name, k in [(x, 0.68) for x in ("crit", "high", "med", "low", "up", "maint")] + [(x, 0.62) for x in ("s1", "s2", "s4", "s6")]:
                txt = mix(rgb(t[name]), k, rgb(t["strong"]))
                grounds = [(n, over(rgb(t[name]), 0.13, g)) for n, g in glass]
                rows.append((f"{name} mark", "glass", *worst(txt, grounds)))
            plain = mix(rgb(t["text"]), 0.78, rgb(t["muted"]))
            rows.append(("plain mark", "glass", *worst(plain, [(n, over(rgb(t["strong"]), 0.07, g)) for n, g in glass])))
            # the bars: glass over what scrolls under them, the canvas or a raised panel
            under = canvas + [("a raised panel", rgb(t["raised"]))]
            bars = [(n, over(rgb(t["bar_glass"][0]), t["bar_glass"][1], c)) for n, c in under]
            rows.append(("bar text", "bar", *worst(rgb(t["bar_fg"]), bars)))
            rows.append(("bar muted", "bar", *worst(rgb(t["bar_muted"]), bars)))
            for name, on, r, where in rows:
                flag = "" if r >= 4.5 else " (below 4.5)"
                print(f"| {name} | {on} | {r:.2f}{flag} | {where} |")
            print()


if __name__ == "__main__":
    main()
