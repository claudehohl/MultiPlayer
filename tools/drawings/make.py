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


# ------------------------------------------------- one song, three players

# The panel's own colours (internal/ui/theme.go), where they differ from the
# ones above.
APPDIM, PETROL, SEP = '#80868f', '#174a55', '#2a2e33'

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
    'note': 'M12 3v10.55c-.59-.34-1.27-.55-2-.55-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4V7h4V3h-6z',
}


def icon(name, cx, cy, size, fill=INK):
    return '<path transform="translate(%s,%s) scale(%s)" d="%s" fill="%s"/>' % (
        num(cx - size / 2), num(cy - size / 2), num(size / (20 if name == 'gear' else 24)), ICONS[name], fill)


def together():
    """The virtual player "Party" on a Pi, a laptop and a phone. All three
    show the same second of the same song, and a tap on one moves them all.
    Then somebody plays another song on the laptop alone, while the others
    play on, and later takes it back to the party.

    It goes as in the program (internal/virtual/arbiter.go): choosing in
    "Play on" only changes what the laptop shows and steers. Its speakers
    leave the party when its own song is played, and come back with the next
    press that changes what the party plays - here the jump in the song."""
    LOOP, LENGTH = 24, 209                   # Desert Radio is 3:29 long
    PHONETAP = 4                             # all jump
    OPEN1, OWN, PLAY = 7, 9, 10.5            # "Play on", Laptop, its play button
    OPEN2, PARTY, BACK = 16, 18, 21          # "Play on", Party, the jump
    # The song's spot from a second of the loop on. The last jump leads back
    # to where the loop begins, so it has no seam: 2:00 at 21 s is 2:03 at 0.
    runs = [(0, 123), (PHONETAP, 48), (BACK, 120)]
    OWNLENGTH, OWNSPOT = 176, 72             # the laptop's own song, Blue Hour
    d = Drawing('together', 1000, 660, LOOP, 1.5,
                'The virtual player Party on a laptop, a Raspberry Pi with a touch display and a '
                'phone: all three play the same second of the same song, and a tap on the '
                'position bar of one moves all three. The laptop plays a song of its own for a '
                'while and then joins the party again.')
    d.add('<rect width="1000" height="660" rx="18" fill="%s"/>' % SURF)

    def during(*spans):
        """A class that shows something only in these spans of the loop."""
        pts = []
        for t0, t1 in spans:
            pts += [(t0, 1)] if t0 == 0 else [(t0 - .001, 0), (t0, 1)]
            pts += [(t1, 1)] if t1 == LOOP else [(t1 - .001, 1), (t1, 0)]
        if pts[0][0] > 0:
            pts = [(0, 0)] + pts
        return d.animate(opacity=pts)

    # One class per second, shared by the three clocks: they cannot differ.
    clock = []
    for t in range(LOOP):
        at, pos = [r for r in runs if r[0] <= t][-1]
        clock.append((during((t, t + 1)), '%d:%02d / 3:29' % divmod(pos + t - at, 60)))
    ownclock = [(during((0, PLAY + 1)), '1:12 / 2:56')]
    for i in range(1, math.ceil(PARTY - PLAY)):
        ownclock.append((during((PLAY + i, PLAY + i + 1)), '%d:%02d / 2:56' % divmod(OWNSPOT + i, 60)))

    def along(value):
        """Points of a property that follows the song's spot: value(0…1)."""
        pts = []
        for (t, pos), end in zip(runs, [r[0] for r in runs[1:]] + [LOOP]):
            pts += [(t + (.12 if t else 0), value((pos + (.12 if t else 0)) / LENGTH)),
                    (end, value((pos + end - t) / LENGTH))]
        return pts

    # Who plays the party, as the interface says it. The laptop is away while
    # its own song plays.
    here, away = during((0, PLAY), (BACK, LOOP)), during((PLAY, BACK))

    def playing(w, h, own=False):
        """The Playing tab on a screen of w x h, in the sizes of the kitchen
        panel, laid out as internal/ui does it (tabLayout, playingLayout,
        transportLayout). A phone has 600 across (zoom 0.6). own: not the
        party, but the laptop's own player, paused until PLAY."""
        upright, bar = h > w, 52
        top = 2 * bar if upright else bar
        a = d.add
        # A little past the edge, or what lies beneath shines through there.
        a('<rect x="-9" y="-9" width="%d" height="%d" fill="%s"/>' % (w + 18, h + 18, BG))
        a('<rect x="-9" y="-9" width="%d" height="%d" fill="%s"/>' % (w + 18, top + 9, BG if own else PETROL))
        for x, s in ((53, 'Playing'), (161, 'Search'), (271, 'Sources')):
            a(text(x, 34, s, 20, AMBER if x == 53 else INK, 700, 'middle'))
        a('<rect y="49" width="106" height="3" fill="%s"/>' % AMBER)
        # Upright the button stands in the middle of the rest of the row.
        name, sw = ('Laptop', 126) if own else ('Party', 108)
        c = (326 + w) / 2 if upright else 326 + sw / 2
        a('<rect x="%s" width="%d" height="52" rx="6" fill="%s"/>' % (num(c - sw / 2), sw, RAISED if own else AMBER))
        a(icon('computer' if own else 'note', c - sw / 2 + 26, 26, 28))
        a(text(c - sw / 2 + 46, 33, name, 20, INK if own else ONAMBER))
        vx, vy = (32, 78) if upright else (326 + sw + 32, 26)
        a(icon('volume', vx + 14, vy, 28))
        v0, v1 = vx + 52, w - 30
        a('<rect x="%d" y="%d" width="%d" height="12" rx="6" fill="%s"/>' % (v0, vy - 6, v1 - v0, RAISED))
        a('<rect x="%d" y="%d" width="%s" height="12" rx="6" fill="%s"/>' % (v0, vy - 6, num((v1 - v0) * .8), INK))
        a('<rect y="%d" width="%d" height="1" fill="%s"/>' % (top, w, SEP))

        # The lines and the buttons, with the room left over shared out. The
        # line of the players gives way where the screen is low (the Pi).
        room = h - top - 1 - 64
        lines = ([('Sofia Brandt Trio', 26, 60), ('Blue Hour', 36, 73)] if own else
                 [('Paloma Reyes', 26, 60), ('Desert Radio', 36, 73)]) + [(None, 30, 65)]
        if not own and sum(l[2] for l in lines) + 51 + 110 + 18 <= room:
            lines.append(('', 20, 51))
        gap = (room - 110 - sum(l[2] for l in lines)) / 3
        y = top + 1 + gap
        for s, size, lh in lines:
            base = y + lh / 2 + size * .36
            if s is None:
                for cls, now in ownclock if own else clock:
                    a(text(w / 2, base, now, size, INK, 400, 'middle', cls + ' m'))
            elif not s:
                for cls, how in ((here, '\u25b6\ufe0e'), (away, '(elsewhere)')):
                    a(text(w / 2, base, 'Kitchen \u25b6\ufe0e \u00b7 Laptop %s \u00b7 Phone \u25b6\ufe0e' % how,
                           size, APPDIM, 400, 'middle', cls))
            else:
                a(text(w / 2, base, s, size, INK if size == 36 else APPDIM, 700 if size == 36 else 400, 'middle'))
            y += lh
        y += gap
        side = min(200, (w - 64) / 3.4)
        x = (w - 3.4 * side - 32) / 2
        for name, bw, size in (('prev', side, 64), ('pause', side * 1.4, 72), ('next', side, 64)):
            a('<rect x="%s" y="%s" width="%s" height="110" rx="8" fill="%s"/>' % (
                num(x), num(y), num(bw), AMBER if name == 'pause' else RAISED))
            if own and name == 'pause':
                a('<g class="%s">%s</g>' % (during((0, PLAY)), icon('play', x + bw / 2, y + 55, size)))
                a('<g class="%s">%s</g>' % (during((PLAY, LOOP)), icon(name, x + bw / 2, y + 55, size)))
            else:
                a(icon(name, x + bw / 2, y + 55, size))
            x += bw + 16

        def track(value):
            if not own:
                return along(value)
            return [(PLAY, value(OWNSPOT / OWNLENGTH)), (PARTY, value((OWNSPOT + PARTY - PLAY) / OWNLENGTH))]

        by, bw = h - 32, w - 36
        a('<rect x="18" y="%d" width="%d" height="12" rx="6" fill="%s"/>' % (by - 6, bw, RAISED))
        a('<g transform="translate(18,%d)"><rect y="-6" width="%d" height="12" rx="3" fill="%s" class="%s"/>'
          '<circle r="18" fill="%s" class="%s"/></g>' % (
              by, bw, AMBER, d.animate(transform=track(lambda p: 'scale(%.4f,1)' % p)),
              AMBER, d.animate(transform=track(lambda p: 'translate(%spx,0px)' % num(p * bw)))))
        return lambda pos: (18 + bw * pos / LENGTH, by)

    def chooser(w, h, chosen):
        """"Play on" as it opens on the laptop, over the whole window."""
        x, y, a = w / 2 - 260, h / 2 - 240, d.add
        a('<rect x="-9" y="-9" width="%d" height="%d" fill="%s"/>' % (w + 18, h + 18, BG))
        a(text(x, y + 50, 'Play on', 28, INK, 700))
        for i, s in enumerate(('Laptop (this one)', 'Kitchen', 'Phone')):
            on, top = s.startswith(chosen), y + 65 + 60 * i
            wide = 10.6 * len(s)             # near enough to centre icon and name
            a('<rect x="%s" y="%s" width="520" height="53" rx="6" fill="%s"/>' % (num(x), num(top), AMBER if on else RAISED))
            a(icon('computer', x + 260 - wide / 2, top + 26, 28))
            a(text(x + 280 - wide / 2, top + 34, s, 20, ONAMBER if on else INK))
        a(text(x + 6, y + 267, 'Virtual players', 15, APPDIM))
        on = chosen == 'Party'
        a('<rect x="%s" y="%s" width="460" height="53" rx="6" fill="%s"/>' % (num(x), num(y + 283), AMBER if on else RAISED))
        a('<rect x="%s" y="%s" width="54" height="53" rx="6" fill="%s"/>' % (num(x + 466), num(y + 283), RAISED))
        a(icon('gear', x + 493, y + 310, 28))
        a(icon('note', x + 140, y + 310, 28))
        a('<circle cx="%s" cy="%s" r="9" fill="#4dd0e1"/><path d="M%s,%sl8,5l-8,5z" fill="#fff"/>' % (
            num(x + 170), num(y + 310), num(x + 167), num(y + 305)))
        a(text(x + 185, y + 317, 'Party \u00b7 3 players', 20, ONAMBER if on else INK))
        for bx, bw, s in ((0, 257, '+  New virtual player'), (263, 257, 'Cancel')):
            a('<rect x="%s" y="%s" width="%d" height="53" rx="6" fill="%s"/>' % (num(x + bx), num(y + 406), bw, RAISED))
            a(text(x + bx + bw / 2, y + 440, s, 20, INK, 400, 'middle'))

    def finger(at, x, y):
        """A fingertip that comes down at a second, and the ring it leaves."""
        dot = d.animate(opacity=[(at - .7, 0), (at - .35, .55), (at + .15, .55), (at + .5, 0)],
                        transform=[(at - .7, 'scale(1.5)'), (at - .1, 'scale(1)')])
        ring = d.animate(opacity=[(at - .01, 0), (at, .9), (at + .7, 0)],
                         transform=[(at, 'scale(1)'), (at + .7, 'scale(3)')])
        d.add('<g transform="translate(%s,%s)"><circle r="13" fill="#fff" class="%s"/>'
              '<circle r="13" fill="none" stroke="#fff" stroke-width="1.5" class="%s"/></g>' % (num(x), num(y), dot, ring))

    def mouse(stops):
        """The laptop's pointer: (second, x, y) of each click. It comes a
        moment before the first, glides on to the next and goes away."""
        at = lambda x, y: 'translate(%spx,%spx)' % (num(x), num(y))
        t0, x0, y0 = stops[0]
        move, see = [(t0 - 1, at(x0 + 40, y0 + 50))], []
        for i, (t, x, y) in enumerate(stops):
            far = i and t - stops[i - 1][0] > 4      # out of sight in between
            if i == 0 or far:
                see += [(t - 1, 0), (t - .7, 1)]
            if i:
                move.append((t - (1 if far else .8), at(*stops[i - 1][1:])))
            for j in range(1, 7):
                u, (_, px, py) = j / 6, stops[i - 1] if i else (0, x0 + 40, y0 + 50)
                e = ease(u, .4, 0, .3, 1)
                move.append((t - .2 - (1 - u) * .6, at(px + (x - px) * e, py + (y - py) * e)))
            if i == len(stops) - 1 or stops[i + 1][0] - t > 4:
                see += [(t + .8, 1), (t + 1.1, 0)]
            ring = d.animate(opacity=[(t - .01, 0), (t, .9), (t + .5, 0)],
                             transform=[(t, 'scale(.4)'), (t + .5, 'scale(1.6)')])
            d.add('<g transform="translate(%s,%s)"><circle r="10" fill="none" stroke="#fff" stroke-width="1.5" class="%s"/></g>' % (
                num(x), num(y), ring))
        d.add('<path d="M0,0v17l4,-3.600l2.800,6.200l2.800,-1.200l-2.800,-6.100h5.400z" fill="#fff" stroke="#111315" stroke-width="1.2" class="%s"/>' % (
            d.animate(transform=move, opacity=see)))

    # All loudspeakers beat as one: one class per arc, shared by the three.
    beat = []
    for i in range(3):
        pts = []
        for b in range(LOOP // 2):
            t = b * 2 + i * .22
            pts += [(t, .12), (t + .18, .85), (t + 1.2, .12)]
        beat.append(d.animate(opacity=pts))
    # The laptop's own song has another beat, and another colour.
    ownbeat = []
    for i in range(3):
        pts, t = [(PLAY, .12)], PLAY + .1 + i * .16
        while t < BACK - 1.1:
            pts += [(t, .12), (t + .14, .85), (t + .9, .12)]
            t += 1.3
        ownbeat.append(d.animate(opacity=pts))

    def sound(x, y, way, color=AMBER, beat=beat):
        d.add('<g transform="translate(%d,%d) scale(%d,1)" fill="none" stroke="%s" stroke-width="3" stroke-linecap="round">%s</g>' % (
            x, y, way, color, ''.join(
                '<path d="M%s,%sA%d,%d 0 0 1 %s,%s" class="%s"/>' % (
                    num(r * .72), num(-r * .69), r, r, num(r * .72), num(r * .69), beat[i])
                for i, r in enumerate((16, 30, 44)))))

    def screen(id, x, y, w, h, scale, r):
        d.defs.append('<clipPath id="%s"><rect width="%d" height="%d" rx="%s"/></clipPath>' % (id, w, h, num(r / scale)))
        d.add('<g transform="translate(%s,%s) scale(%s)"><g clip-path="url(#%s)">' % (num(x), num(y), num(scale), id))
        spot = playing(w, h)
        if id == 'laptop':
            for spans, draw in ((((OWN, PARTY),), lambda: playing(w, h, True)),
                                (((OPEN1, OWN),), lambda: chooser(w, h, 'Party')),
                                (((OPEN2, PARTY),), lambda: chooser(w, h, 'Laptop'))):
                d.add('<g class="%s">' % during(*spans))
                draw()
                d.add('</g>')
        d.add('</g></g>')
        return lambda pos: (x + spot(pos)[0] * scale, y + spot(pos)[1] * scale)

    edge = 'stroke="#454c55" stroke-width="2"'

    d.add('<rect x="32" y="28" width="484" height="318" rx="14" fill="#0b0c0d" %s/>' % edge)
    laptop = screen('laptop', 44, 40, 1000, 640, .46, 4)
    d.add('<path d="M6,346h536v6a14,14 0 0 1 -14,14h-508a14,14 0 0 1 -14,-14z" fill="#3a4048"/>'
          '<path d="M224,346h100a8,8 0 0 1 -8,7h-84a8,8 0 0 1 -8,-7z" fill="#262a30"/>')
    d.add(text(34, 396, 'Laptop', 18, DIM, 600))
    for cls, color, b in ((here, AMBER, beat), (away, '#6cb6e0', ownbeat)):
        d.add('<g class="%s">' % cls)
        sound(536, 130, 1, color, b)
        d.add('</g>')

    # The Pi's touch display on its stand.
    d.add('<path d="M400,628h212l22,20h-256z" fill="#3a4048"/>')
    d.add('<rect x="284" y="352" width="444" height="278" rx="16" fill="#0b0c0d" %s/>' % edge)
    screen('pi', 298, 366, 800, 480, .52, 4)
    d.add(text(266, 622, 'Kitchen', 18, DIM, 600, 'end'))
    sound(268, 490, -1)

    # The phone, with room for its status bar at the top.
    d.add('<rect x="744" y="70" width="232" height="478" rx="28" fill="#0b0c0d" %s/>' % edge)
    d.add('<rect x="834" y="83" width="52" height="5" rx="2.5" fill="#30353c"/>')
    phone = screen('phone', 752, 100, 600, 1130, .36, 6)
    d.add('<rect x="826" y="521" width="68" height="4" rx="2" fill="#5f656d"/>')
    d.add(text(860, 582, 'Phone', 18, DIM, 600, 'middle'))
    sound(728, 210, -1)

    finger(PHONETAP, *phone(48))
    px = lambda x, y: (44 + x * .46, 40 + y * .46)       # on the laptop's screen
    mouse([(OPEN1, *px(395, 30)), (OWN, *px(560, 175)), (PLAY, *px(520, 430)),
           (OPEN2, *px(400, 30)), (PARTY, *px(480, 392)), (BACK, *laptop(120))])
    return d


DRAWINGS = [walze, together]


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
