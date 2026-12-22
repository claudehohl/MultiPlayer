# make.py OUT [--at SECONDS] [NAME …] – draw the animated pictures of the
# README and docs/architecture.md (media/*.svg).
#
# GitHub shows an SVG through <img>. There its CSS animations run, but no
# script does, and nothing outside the file is loaded: no fonts, no pictures.
# So every movement is worked out here and written into the file as CSS
# keyframes. Needs only Python's standard library:
#
#   python3 tools/drawings/make.py media
#
# With names (walze) it draws only those. --at 8.5 freezes every animation at
# that second, to look at one moment in a screenshot; never put such a file
# into media/.
#
# Each drawing has one loop that all its animations share, and a moment
# (still) that shows when the reader's system asks for less motion.
#
# The numbers in the drawings (seconds, block sizes, dBFS) come from the
# code. When one changes there, change it here too.
import math
import os
import sys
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


# ---------------------------------------------------------------- the Walze

# Made-up songs, the same as in the screenshots (tools/screenshots/music.sh).
SONGS = {
    1: ('Low Tide', 'Marla Venn'), 2: ('Paper Boats', 'Marla Venn'),
    3: ('Second Cup', 'The Kettle Drums'), 4: ('Last Tram', 'Ostinato Club'),
    5: ('Blue Hour', 'Sofia Brandt Trio'), 6: ('Long Grass', 'Juno Akers'),
    8: ('Desert Radio', 'Paloma Reyes'), 9: ('Northern Line', 'The Lamplighters'),
    10: ('Moth', 'The Lamplighters'),
}


def walze():
    STEP, TURN, OUT = 3.4, .9, .5
    # The Walze after each step, by the rules of internal/queue:
    # songs, index of the current one, index of a spontaneous one.
    states = [
        ([1, 2, 3, 4, 5, 6], 2, None),
        ([1, 2, 3, 4, 5, 6], 3, None),
        ([1, 2, 3, 8, 4, 5, 6], 4, 3),
        ([1, 2, 3, 8, 4, 5, 6], 4, None),
        ([1, 2, 3, 8, 4, 5, 6, 9], 4, None),
        ([1, 2, 3, 8, 4, 10, 5, 6, 9], 4, None),
        ([1, 2, 3, 8, 4, 10, 5, 6, 9], 5, None),
    ]
    says = [
        ('The Walze keeps what was played', 'Played songs roll up and turn grey. What comes next waits below.'),
        ('The song ends', 'The Walze rolls on by one. The next song was loaded ahead: no gap.'),
        ('Double tap in the library', 'The song plays at once, one row above the one it interrupts.'),
        ('The spontaneous song ends', 'The interrupted one fades back in over 4 s, where it went quiet.'),
        ('Dragged onto the lower half', 'The song goes to the end of the Walze.'),
        ('Dragged onto the upper half', 'The song comes next.'),
        ('On to the next', 'The song just dropped has its turn.'),
    ]
    end = STEP * len(states)
    d = Drawing('walze', 800, 496, end + .2, 2 * STEP + 2,
                'The Walze, a roller of songs: played songs roll up and turn grey, the current '
                'one is highlighted in the middle, a double tapped song plays one row above the '
                'one it interrupts, and dragged songs go next or to the end.')

    X, Y, W, H = 16, 16, 768, 384            # the opening the roller shows in
    RH, ROW = 62, W - 44                     # a row, flat
    STEPDEG, R, P = 19, 190, 1070            # degrees per row, radius, eye

    def place(off, dx=0):
        """A row off rows below the middle, as seen from the front: the
        roller's perspective worked out, for an SVG has no 3D. The rows'
        slightly slanted sides are left out."""
        a = math.radians(max(-5, min(5, off)) * STEPDEG)

        def seen(ly):
            z = R * math.cos(a) - R - ly * math.sin(a)
            return (R * math.sin(a) + ly * math.cos(a)) * P / (P - z), P / (P - z)
        top, bottom = seen(-RH / 2)[0], seen(RH / 2)[0]
        return 'translate(%spx,%spx) scale(%s,%s)' % (
            num(X + 26 + ROW / 2 + dx), num(Y + H / 2 + (top + bottom) / 2),
            num(seen(0)[1]), num(max((bottom - top) / RH, .001)))

    def light(off):
        return 0 if abs(off) > 4 else 1 - abs(off) * .11

    def kind(i, cur, spont):
        if i == spont:
            return 'spont'
        if i == cur:
            return 'int' if spont is not None else 'cur'
        return 'played' if i < cur else 'next'

    look = {  # row, border, title, artist
        'played': ('#16181b', '#16181b', '#868d96', '#6d747d'),
        'cur': (AMBER, AMBER, ONAMBER, ONAMBER2),
        'spont': (AMBER, AMBER, ONAMBER, ONAMBER2),
        'int': (AMBERBG, AMBER, AMBER2, DIM),
        'next': (RAISED, RAISED, INK, DIM),
    }
    badge = {  # words, width, ground, border, ink
        'played': ('played', 76, 'none', '#3a4048', '#7a818a'),
        'cur': ('playing', 84, ONAMBER, ONAMBER, AMBER),
        'spont': ('spontaneous', 126, ONAMBER, ONAMBER, AMBER2),
        'int': ('interrupted', 116, 'none', AMBER, AMBER),
    }

    d.defs.append(
        '<clipPath id="win"><rect x="%d" y="%d" width="%d" height="%d" rx="12"/></clipPath>' % (X, Y, W, H)
        + '<linearGradient id="drum" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#0c0d0f"/>'
          '<stop offset=".3" stop-color="#1b1e22"/><stop offset=".5" stop-color="#22262b"/>'
          '<stop offset=".7" stop-color="#1b1e22"/><stop offset="1" stop-color="#0c0d0f"/></linearGradient>'
        + '<linearGradient id="dusk" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#0c0d0f"/>'
          '<stop offset=".17" stop-color="#0c0d0f" stop-opacity="0"/><stop offset=".83" stop-color="#0c0d0f" stop-opacity="0"/>'
          '<stop offset="1" stop-color="#0c0d0f"/></linearGradient>')
    d.add('<rect width="800" height="496" rx="18" fill="%s"/>' % SURF)
    d.add('<g clip-path="url(#win)"><rect x="%d" y="%d" width="%d" height="%d" fill="url(#drum)"/>' % (X, Y, W, H))
    # The loop's seam: the rows go dark, and the first state comes up again.
    d.add('<g class="%s">' % d.animate(opacity=[(0, 0), (.4, 1), (end - OUT, 1), (end, 0)]))

    for id, (title, artist) in SONGS.items():
        # Where the song is after each step, seen from the one that plays.
        offs, kinds = [], []
        for songs, cur, spont in states:
            if id in songs:
                i = songs.index(id)
                offs.append(i - (cur if spont is None else spont))
                kinds.append(kind(i, cur, spont))
            else:
                offs.append(None)
                kinds.append(None)
        first = next(i for i, o in enumerate(offs) if o is not None)
        move, op = [], []
        o, dx, li = offs[first], 0, light(offs[first])
        if first:                    # comes in from the library, on the left
            dx, li = -170, 0
        move.append((0, place(o, dx)))
        op.append((0, num(li)))
        for s in range(max(first, 1), len(states)):
            t, to = s * STEP, offs[s]
            if to != o or dx or li != light(to):
                for j in range(13):
                    # Closer together at the start, where the movement is fast.
                    u = (j / 12) ** 1.6
                    e = ease(u)
                    move.append((t + u * TURN, place(o + (to - o) * e, dx * (1 - e))))
                op += [(t, num(li)), (t + (.45 if dx else TURN), num(light(to)))]
            o, dx, li = to, 0, light(to)

        def paint(col):
            k = kinds[first]
            pts = [(0, look[k][col])]
            for s in range(first + 1, len(states)):
                if kinds[s] != k:
                    pts += [(s * STEP, look[k][col]), (s * STEP + .5, look[kinds[s]][col])]
                    k = kinds[s]
            return pts

        l, r = -ROW / 2, ROW / 2
        d.add('<g class="%s">' % d.animate(transform=move, opacity=op))
        d.add('<rect x="%s" y="%s" width="%s" height="%s" rx="10" stroke-width="2" class="%s"/>' % (
            num(l + 1), num(-RH / 2 + 2), num(ROW - 2), num(RH - 4), d.animate(fill=paint(0), stroke=paint(1))))
        ink, dim = d.animate(fill=paint(2)), d.animate(fill=paint(3))
        d.add('<path d="M%s,-7h20v2.5h-20zM%s,-1h20v2.5h-20zM%s,5h20v2.5h-20z" class="%s"/>' % (
            (num(l + 18),) * 3 + (dim,)))
        d.add(text(l + 56, -3, title, 21, None, 600, cls=ink))
        d.add(text(l + 56, 19, artist, 16, None, cls=dim))
        for k, (word, w, ground, border, col) in badge.items():
            on = [k == q for q in kinds]
            if not any(on):
                continue
            pts = [(0, int(on[0]))]
            for s in range(1, len(on)):
                if on[s] != on[s - 1]:
                    pts += [(s * STEP, int(on[s - 1])), (s * STEP + .4, int(on[s]))]
            d.add('<g class="%s"><rect x="%s" y="-15" width="%d" height="30" rx="15" fill="%s" stroke="%s" stroke-width="1.5"/>%s</g>' % (
                d.animate(opacity=pts), num(r - 14 - w), w, ground, border,
                text(r - 14 - w / 2, 5.5, word, 16, col, 600, 'middle')))
        d.add('</g>')
    d.add('</g><rect x="%d" y="%d" width="%d" height="%d" fill="url(#dusk)"/>' % (X, Y, W, H))
    d.add('<path d="M%d,%dl14,11l-14,11z" fill="%s"/></g>' % (X, Y + H / 2 - 11, AMBER))

    captions(d, 24, 438, [(i * STEP, (i + 1) * STEP, *s) for i, s in enumerate(says)])
    for i in range(len(states)):
        c = d.animate(fill=[(0, AMBER)] if i == 0 else
                      [(0, LINE), (i * STEP, LINE), (i * STEP + .3, AMBER), (end - .3, AMBER), (end, LINE)])
        d.add('<rect x="%d" y="427" width="16" height="5" rx="2.5" class="%s"/>' % (776 - (len(states) - i) * 21 + 5, c))
    return d


DRAWINGS = [walze]


def main():
    global FREEZE
    args = sys.argv[1:]
    if '--at' in args:
        i = args.index('--at')
        FREEZE = float(args[i + 1])
        del args[i:i + 2]
    if not args:
        sys.exit('usage: make.py OUT [--at SECONDS] [NAME …]')
    out, names = args[0], args[1:]
    os.makedirs(out, exist_ok=True)
    for f in DRAWINGS:
        if names and f.__name__ not in names:
            continue
        path = os.path.join(out, f.__name__ + '.svg')
        s = f().svg()
        with open(path, 'w', encoding='utf-8', newline='\n') as w:
            w.write(s)
        print(path, len(s.encode()) // 1024, 'KB')


main()
