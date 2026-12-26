# kit.py - what the drawings share: colours, the interface's icons, and a
# Drawing that turns movements into CSS keyframes. See make.py.
import random
from xml.sax.saxutils import escape

BG, SURF, RAISED = '#111315', '#1b1e22', '#262a30'
INK, DIM, FAINT, LINE = '#ececec', '#a2a8b0', '#5f656d', '#30353c'
AMBER, AMBER2, AMBERDIM, AMBERBG = '#f5a623', '#ffd48a', '#5c4316', '#2a2418'
ONAMBER, ONAMBER2 = '#141008', '#4a3410'

# Set by --at: the second every animation stands still at.
FREEZE = None


def num(v):
    """A number as short as it can be: the files hold thousands of them."""
    s = '%.3f' % v
    s = s.rstrip('0').rstrip('.')
    return '0' if s in ('-0', '') else s


def ease(u, x1=.3, y1=.7, x2=.2, y2=1.0):
    """CSS's cubic-bezier(x1, y1, x2, y2) at time u."""
    if u <= 0:
        return 0.0
    if u >= 1:
        return 1.0
    lo, hi = 0.0, 1.0
    for _ in range(40):
        s = (lo + hi) / 2
        x = 3 * (1 - s) ** 2 * s * x1 + 3 * (1 - s) * s * s * x2 + s ** 3
        lo, hi = (s, hi) if x < u else (lo, s)
    return 3 * (1 - s) ** 2 * s * y1 + 3 * (1 - s) * s * s * y2 + s ** 3


class Drawing:
    def __init__(self, name, w, h, loop, still, label):
        self.name, self.w, self.h = name, w, h
        self.loop, self.still, self.label = loop, still, label
        self.base, self.moving, self.frames = [], [], []
        self.body, self.defs = [], []
        self.n = 0

    def add(self, s):
        self.body.append(s)

    def animate(self, **props):
        """A class that moves CSS properties: animate(opacity=[(second,
        value), …]). Values between two points are run through evenly; before
        the first and after the last point they stand still. Underscores in a
        name stand for dashes."""
        self.n += 1
        cls, runs = 'a%d' % self.n, []
        for prop, pts in props.items():
            prop = prop.replace('_', '-')
            if len({v for _, v in pts}) == 1:
                self.base.append('.%s{%s:%s}' % (cls, prop, pts[0][1]))
                continue
            pts = [p for i, p in enumerate(pts)
                   if not 0 < i < len(pts) - 1
                   or not pts[i - 1][1] == p[1] == pts[i + 1][1]]
            if pts[0][0] > 0:
                pts = [(0, pts[0][1])] + pts
            if pts[-1][0] < self.loop:
                pts = pts + [(self.loop, pts[-1][1])]
            k = 'k%d' % len(self.frames)
            self.frames.append('@keyframes %s{%s}' % (k, ''.join(
                '%s%%{%s:%s}' % (num(t / self.loop * 100), prop, v) for t, v in pts)))
            runs.append('%s %ss linear infinite' % (k, num(self.loop)))
            # What stands there without motion: the last point before still.
            v = [v for t, v in pts if t <= self.still][-1]
            self.base.append('.%s{%s:%s}' % (cls, prop, v))
        if runs:
            self.moving.append('.%s{animation:%s}' % (cls, ','.join(runs)))
        return cls

    def svg(self):
        moving = ''.join(self.moving)
        if FREEZE is not None:
            moving += '*{animation-play-state:paused!important;animation-delay:-%ss!important}' % num(FREEZE)
        style = ('text{font-family:"Noto Sans",system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}'
                 '.m{font-family:"Noto Sans Mono",ui-monospace,Menlo,Consolas,monospace}'
                 + ''.join(self.base)
                 + '@media(prefers-reduced-motion:no-preference){' + moving + '}'
                 + '\n'.join(self.frames))
        return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="%s">\n'
                '<!-- made by tools/drawings/make.py: change it there -->\n'
                '<style>%s</style>\n<defs>%s</defs>\n%s\n</svg>\n') % (
            self.w, self.h, self.w, self.h, escape(self.label, {'"': '&quot;'}),
            style, ''.join(self.defs), '\n'.join(self.body))


def text(x, y, s, size=16, fill=INK, weight=400, anchor='start', cls=''):
    return '<text x="%s" y="%s" font-size="%s"%s%s%s%s>%s</text>' % (
        num(x), num(y), num(size),
        ' fill="%s"' % fill if fill else '',
        ' font-weight="%d"' % weight if weight != 400 else '',
        ' text-anchor="%s"' % anchor if anchor != 'start' else '',
        ' class="%s"' % cls if cls else '', escape(s))


def captions(d, x, y, items, fade=.25):
    """Two lines under a drawing that change with it. items: (from second,
    to second, headline, explanation)."""
    for t0, t1, head, line in items:
        pts = [(t0, 0), (t0 + fade, 1), (t1 - fade, 1), (t1, 0)]
        c = d.animate(opacity=pts)
        d.add('<g class="%s">%s%s</g>' % (
            c, text(x, y, head, 21, INK, 700), text(x, y + 28, line, 18, DIM)))


# The panel's own colours (internal/ui/theme.go), where they differ from the
# ones above.
APPDIM, PETROL, SEP, WAVE = '#80868f', '#174a55', '#2a2e33', '#5a6069'


def loudness(song, n):
    """A made-up waveform of n columns, 0..1. The song's name seeds it: the
    same song looks the same in every drawing and in every run. Parts of
    different loudness, with beats on top, quiet at both ends."""
    r = random.Random(song)
    parts = [r.uniform(.45, .85) for _ in range(9)]
    out = []
    for i in range(n):
        u = i / (n - 1)
        k = u * (len(parts) - 1)
        j = min(int(k), len(parts) - 2)
        v = parts[j] + (parts[j + 1] - parts[j]) * (k - j) + r.uniform(-.2, .15)
        out.append(max(.05, min(1, v * min(1, .25 + u * 14, .1 + (1 - u) * 14))))
    return out


def seekbar(d, x, y, w, track, song=None, plain=None, wave=None):
    """The bar of the Playing tab (internal/ui/bar.go), y its middle. track
    is (second, 0..1). With a song it is the song's waveform, without one the
    plain bar with its knob. plain and wave are classes that say when each is
    seen, for a drawing that shows one turn into the other.

    The waveform is a grey and an amber strip behind a sheet in the colour of
    the background, with a hole for each column. So only one rectangle moves,
    and not a hundred columns."""
    grow = d.animate(transform=[(t, 'scale(%.4f,1)' % v) for t, v in track])
    if plain or not song:
        d.add('<g transform="translate(%s,%s)"%s><rect y="-6" width="%s" height="12" rx="6" fill="%s"/>'
              '<rect y="-6" width="%s" height="12" rx="3" fill="%s" class="%s"/><circle r="18" fill="%s" class="%s"/></g>' % (
                  num(x), num(y), ' class="%s"' % plain if plain else '', num(w), RAISED, num(w), AMBER, grow,
                  AMBER, d.animate(transform=[(t, 'translate(%spx,0px)' % num(v * w)) for t, v in track])))
    if not song:
        return
    # layoutWave: columns of 4 with gaps of 2, 70 % of each above the line.
    n = int((w + 2) / 6)
    step, full, line = (w + 2) / n, 56, -28 + 56 * .7
    holes = ''
    for i, v in enumerate(loudness(song, n)):
        h = max(3, full * v)
        holes += 'M%s,%sh%sv%sh-%sz' % (num(round(step * i, 1)), num(round(line - h * .7, 1)), num(round(step - 2, 1)),
                                       num(round(h, 1)), num(round(step - 2, 1)))
    d.add('<g transform="translate(%s,%s)"%s><rect y="-29" width="%s" height="58" fill="%s"/>'
          '<rect y="-29" width="%s" height="58" fill="%s" class="%s"/>'
          '<path d="M-2,-31h%sv62h-%sz%s" fill="%s" fill-rule="evenodd"/></g>' % (
              num(x), num(y), ' class="%s"' % wave if wave else '', num(w), WAVE, num(w), AMBER, grow,
              num(w + 4), num(w + 4), holes, BG))

# The interface's icons, from Fyne's theme (24 x 24, the gear 20 x 20).
ICONS = {
    'prev': 'M6 6h2v12H6zm3.5 6l8.5 6V6z',
    'next': 'M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z',
    'pause': 'M6 19h4V5H6v14zm8-14v14h4V5h-4z',
    'play': 'M8 5v14l11-7z',
    'gear': 'M15.95 '
            '10.78c.03-.25.05-.51.05-.78s-.02-.53-.06-.78l1.69-1.32c.15-.12.19-.34.1-.51l-1.6-2.77c-.1-.18-.31-.24-.49-.18l-1.99.8c-.42-.32-.86-.58-1.35-.78L12 '
            '2.34c-.03-.2-.2-.34-.4-.34H8.4c-.2 0-.36.14-.39.34l-.3 '
            '2.12c-.49.2-.94.47-1.35.78l-1.99-.8c-.18-.07-.39 0-.49.18l-1.6 2.77c-.1.18-.06.39.1.51l1.69 '
            '1.32c-.04.25-.07.52-.07.78s.02.53.06.78L2.37 12.1c-.15.12-.19.34-.1.51l1.6 '
            '2.77c.1.18.31.24.49.18l1.99-.8c.42.32.86.58 1.35.78l.3 2.12c.04.2.2.34.4.34h3.2c.2 0 '
            '.37-.14.39-.34l.3-2.12c.49-.2.94-.47 1.35-.78l1.99.8c.18.07.39 0 '
            '.49-.18l1.6-2.77c.1-.18.06-.39-.1-.51l-1.67-1.32zM10 13c-1.65 0-3-1.35-3-3s1.35-3 3-3 3 1.35 3 '
            '3-1.35 3-3 3z',
    'computer': 'M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.1-.9-2-2-2H4c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2H0v2h24v-2h-4zM4 6h16v10H4V6z',
    'volume': 'M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02z'
              'M14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z',
    'folder': 'M10 4H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.100.9 2 2 2h16c1.100 0 2-.9 2-2V8c0-1.100-.9-2-2-2h-8l-2-2z',
    'up': 'M4 12l1.410 1.410L11 7.830V20h2V7.830l5.580 5.590L20 12l-8-8-8 8z',
    'bin': 'M6 19c0 1.100.9 2 2 2h8c1.100 0 2-.9 2-2V7H6v12zM19 4h-3.500l-1-1h-5l-1 1H5v2h14V4z',
    'note': 'M12 3v10.55c-.59-.34-1.27-.55-2-.55-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4V7h4V3h-6z',
}


def icon(name, cx, cy, size, fill=INK):
    return '<path transform="translate(%s,%s) scale(%s)" d="%s" fill="%s"/>' % (
        num(cx - size / 2), num(cy - size / 2), num(size / (20 if name == 'gear' else 24)), ICONS[name], fill)
