#!/usr/bin/env python3
"""Turns a terminal session script into the animated SVG used in the README.

    python3 scripts/demo_svg.py > docs/demo.svg

The session below is the Java Maven demo (scripts/demo.sh java-maven); its
output is copied from docs/demo-output/java-maven.txt. Lines appear one after
another, then the whole frame loops. Only the standard library is used.
"""
from html import escape

# (text, style, pause before the line in seconds)
SESSION = [
    ("$ bugdecoy run", "cmd", 0.6),
    ("4 of 5 mutants on the changed lines escaped the tests", "bad", 1.6),
    ("Score on changed lines: 20% (1 of 5 detected)", "bad", 0.3),
    ("  PriceCalculator.java:16  Replaced double multiplication with division", "dim", 0.3),
    ("  PriceCalculator.java:17  changed conditional boundary", "dim", 0.2),
    ("  PriceCalculator.java:17  negated conditional", "dim", 0.2),
    ("  PriceCalculator.java:18  Replaced double multiplication with division", "dim", 0.2),
    ("Agent-ready report: .bugdecoy/report.md", "out", 0.4),
    ("", "out", 0.2),
    ("# the coding agent reads the report and adds a real test", "note", 1.2),
    ("$ bugdecoy verify", "cmd", 1.2),
    ("Re-check passed: 4 of 4 escaped mutants are now caught", "good", 1.6),
    ("Now caught: 4, still escaping: 0, newly escaping: 0", "out", 0.3),
]
HOLD = 4.0  # seconds the finished frame stays before the loop restarts

COLORS = {"cmd": "#e6edf3", "out": "#c9d1d9", "dim": "#8b949e", "note": "#7d8590",
          "bad": "#ff7b72", "good": "#3fb950"}
WIDTH, LINE, TOP, LEFT = 760, 22, 48, 20


def main() -> None:
    times, t = [], 0.0
    for _, _, pause in SESSION:
        t += pause
        times.append(t)
    total = t + HOLD
    height = TOP + LINE * len(SESSION) + 16
    out = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{WIDTH}" height="{height}" '
        f'viewBox="0 0 {WIDTH} {height}" role="img" '
        'aria-label="bugdecoy run finds 4 escaped mutants; after the agent adds a test, verify passes">',
        "<style>",
        "text{font:13px ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;white-space:pre;opacity:0}",
    ]
    for i, at in enumerate(times):
        show = at / total * 100
        out.append(
            f"@keyframes l{i}{{0%,{show:.2f}%{{opacity:0}}{show + 0.01:.2f}%,98%{{opacity:1}}100%{{opacity:0}}}}"
            f".l{i}{{animation:l{i} {total:.1f}s linear infinite}}")
    out += [
        "@media (prefers-reduced-motion:reduce){text{animation:none!important;opacity:1}}",
        "</style>",
        f'<rect width="{WIDTH}" height="{height}" rx="8" fill="#0d1117"/>',
        '<circle cx="20" cy="18" r="6" fill="#ff5f57"/><circle cx="40" cy="18" r="6" fill="#febc2e"/>'
        '<circle cx="60" cy="18" r="6" fill="#28c840"/>',
    ]
    for i, (text, style, _) in enumerate(SESSION):
        y = TOP + i * LINE
        out.append(f'<text class="l{i}" x="{LEFT}" y="{y}" fill="{COLORS[style]}" xml:space="preserve">{escape(text)}</text>')
    out.append("</svg>")
    print("\n".join(out))


if __name__ == "__main__":
    main()
