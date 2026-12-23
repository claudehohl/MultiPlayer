# arch.py - the animated pictures of docs/architecture.md, one per mechanism.
# Drawn by make.py. Amber is music, blue the home network, grey data and
# commands. Every number shown stands in the code; the drawing names where.
import math
import random

from guide import at, board, during, glide, group, rect, steps, touch
from kit import *

NET, NETDIM, NETBG, RED = '#6cb6e0', '#1d3a4a', '#18262e', '#ec6a55'
WIRE, GONE = '#59606a', '#16181b'
EDGE = ' stroke="#454c55" stroke-width="2"'


# --------------------------------------------------------------- shared parts

def dots(d, pts, color, n=2, period=2, r=4.5, cls=''):
    """n dots that run along a line of points, over and over. period divides
    the loop, or they would hop where it begins again."""
    way = [0]
    for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
        way.append(way[-1] + math.hypot(x1 - x0, y1 - y0))

    def spot(u):
        s = u * way[-1]
        for i in range(1, len(way)):
            if s <= way[i] or i == len(way) - 1:
                f = (s - way[i - 1]) / ((way[i] - way[i - 1]) or 1)
                (x0, y0), (x1, y1) = pts[i - 1], pts[i]
                return at(x0 + (x1 - x0) * f, y0 + (y1 - y0) * f)
    for k in range(n):
        first = k / n                        # where the dot is at second 0
        marks = [(0, spot(first))] + [((w / way[-1] - first) * period, spot(w / way[-1]))
                                      for w in way if w / way[-1] > first]
        if first:
            marks += [(marks[-1][0] + .001, spot(0))]
            marks += [((1 - first + w / way[-1]) * period, spot(w / way[-1])) for w in way[1:] if w / way[-1] < first]
            marks += [(period, spot(first))]
        d.n += 1
        c, key = 'a%d' % d.n, 'k%d' % len(d.frames)
        d.frames.append('@keyframes %s{%s}' % (key, ''.join(
            '%s%%{transform:%s}' % (num(t / period * 100), v) for t, v in marks)))
        d.moving.append('.%s{animation:%s %ss linear infinite}' % (c, key, num(period)))
        d.base.append('.%s{transform:%s}' % (c, spot(first)))
        d.add('<g class="%s"><circle r="%s" fill="%s" class="%s"/></g>' % (cls, num(r), color, c))


def line(d, pts, color=WIRE, width=2, head=True, tail=False, dash='', cls=''):
    """A line of points, with an arrow at its end (head) and start (tail)."""
    key = 'h' + color.strip('#')
    if (head or tail) and not any(key in s for s in d.defs):
        d.defs.append('<marker id="%s" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="13" markerHeight="13" '
                      'markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="%s"/></marker>' % (key, color))
    d.add('<path d="M%s" fill="none" stroke="%s" stroke-width="%s"%s%s%s%s/>' % (
        'L'.join('%s,%s' % (num(x), num(y)) for x, y in pts), color, num(width),
        ' stroke-dasharray="%s"' % dash if dash else '', ' marker-end="url(#%s)"' % key if head else '',
        ' marker-start="url(#%s)"' % key if tail else '', ' class="%s"' % cls if cls else ''))


def box(x, y, w, h, title, *lines, kind=''):
    """A part of the program. kind: a for music, n for the network."""
    fill, edge = {'a': (AMBERBG, AMBERDIM), 'n': (NETBG, '#2f566b')}.get(kind, (RAISED, '#3a4048'))
    out = rect(x, y, w, h, fill, 10, ' stroke="%s" stroke-width="1.5"' % edge)
    top = y + h / 2 - (len(lines) * 20) / 2 + 6
    out += text(x + 16, top, title, 19, INK, 700)
    for i, s in enumerate(lines):
        out += text(x + 16, top + 22 + 20 * i, s, 16, NET if kind == 'n' else DIM)
    return out


def packet(d, t0, t1, a, b, color=NET, r=7):
    """One dot from a to b between two seconds."""
    d.add('<g class="%s"><circle r="%s" fill="%s" class="%s"/></g>' % (
        during(d, (t0, t1)), num(r), color, d.animate(transform=glide([(t0, *a), (t1, *b)]))))


def laptop(x, y, w=96, screen=BG):
    return (rect(x + w * .1, y, w * .8, w * .52, screen, 5, EDGE)
            + '<path d="M%s,%sh%s l-7,8h-%sz" fill="#3a4048"/>' % (num(x), num(y + w * .52 + 2), num(w), num(w - 14)))


def panel(x, y, w=96, screen=BG):
    return (rect(x, y, w, w * .6, screen, 6, EDGE)
            + '<path d="M%s,%sh%sl6,8h-%sz" fill="#3a4048"/>' % (num(x + w * .3), num(y + w * .6 + 1), num(w * .4), num(w * .4 + 12)))


def phone(x, y, w=38, screen=BG):
    return rect(x, y, w, w * 1.8, screen, 7, EDGE) + rect(x + w * .35, y + 5, w * .3, 2.5, '#454c55', 1)


# --------------------------------------------------------------- the whole map

def overview():
    d = Drawing('overview', 1000, 684, 12, 1, 'The parts of MultiPlayer. Sources are scanned into SQLite, and the interface '
                'shows the library from there. The player decides what plays: the song is read ahead, decoded and mixed by the '
                'engine, and goes to the speaker. Over the home network, players share music, commands, plans and updates.')
    d.add('<rect width="1000" height="684" rx="18" fill="%s"/>' % SURF)

    # Wires first; the boxes cover their ends.
    bus = 212
    for y in (81, 147, 213, 279):
        line(d, [(186, y), (bus, y)], head=False)
    line(d, [(bus, 81), (bus, 279)], head=False)
    line(d, [(bus, 278), (bus, 408)], AMBER, 2.5, head=False)
    line(d, [(bus, 86), (240, 86)])
    line(d, [(325, 116), (325, 162)])
    line(d, [(410, 215), (432, 215), (432, 130), (452, 130)])
    line(d, [(712, 86), (772, 86)], tail=True)
    line(d, [(870, 116), (870, 156)], tail=True)
    line(d, [(772, 104), (742, 104), (742, 356)], AMBER, 2.5)
    line(d, [(bus, 408), (240, 408)], AMBER, 2.5)
    line(d, [(400, 408), (440, 408)], AMBER, 2.5)
    line(d, [(600, 408), (640, 408)], AMBER, 2.5)
    line(d, [(820, 408), (872, 408)], AMBER, 2.5)
    line(d, [(730, 530), (730, 462)], NET)
    line(d, [(600, 562), (640, 562)], NET, tail=True)
    line(d, [(440, 562), (400, 562)], NET, tail=True)
    line(d, [(520, 594), (520, 624), (922, 624), (922, 600)], NET, tail=True)
    dots(d, [(186, 279), (bus, 279), (bus, 408), (240, 408)], AMBER, 3, 3)
    for a, b in ((400, 440), (600, 640), (820, 872)):
        dots(d, [(a - 6, 408), (b, 408)], AMBER, 2, 1)
    dots(d, [(772, 104), (742, 104), (742, 356)], AMBER, 1, 3)
    dots(d, [(186, 147), (bus, 147), (bus, 86), (240, 86)], '#a2a8b0', 1, 2, 4)
    dots(d, [(325, 116), (325, 162)], '#a2a8b0', 1, 1.5, 4)
    dots(d, [(410, 215), (432, 215), (432, 130), (452, 130)], '#a2a8b0', 1, 2, 4)
    dots(d, [(712, 86), (772, 86)], '#a2a8b0', 1, 2, 4)
    dots(d, [(520, 594), (520, 624), (922, 624), (922, 600)], NET, 3, 4, 4)
    dots(d, [(922, 600), (922, 624), (520, 624), (520, 594)], NET, 2, 6, 4)
    dots(d, [(730, 530), (730, 462)], NET, 1, 2, 4)

    d.add(text(18, 36, 'Sources', 19, INK, 700))
    for i, (s, url) in enumerate((('Folder', 'file://'), ('Windows share', 'smb://'), ('Radio station', 'https://'), ('Other player', 'multiplayer://'))):
        d.add(box(18, 52 + 66 * i, 168, 58, s, url, kind='n' if i == 3 else ''))
    d.add(box(240, 54, 170, 64, 'Scan', 'in the background'))
    d.add('<path d="M240,178v96a85,15 0 0 0 170,0v-96" fill="#2b3037" stroke="#3a4048" stroke-width="1.5"/>'
          '<ellipse cx="325" cy="178" rx="85" ry="15" fill="#3d434b" stroke="#3a4048" stroke-width="1.5"/>'
          + text(325, 222, 'SQLite', 19, INK, 700, 'middle') + text(325, 244, 'library, Walze,', 16, DIM, 400, 'middle')
          + text(325, 264, 'settings', 16, DIM, 400, 'middle'))

    # The interface: library on the left, Walze on the right.
    d.add(rect(452, 40, 260, 168, '#0b0c0d', 12, EDGE) + rect(462, 50, 240, 148, BG, 4))
    d.add(rect(470, 58, 34, 6, FAINT, 3) + rect(510, 58, 34, 6, AMBER, 3) + rect(550, 58, 34, 6, FAINT, 3)
          + rect(610, 59, 84, 5, LINE, 2) + rect(610, 59, 56, 5, INK, 2))
    for i in range(5):
        d.add(rect(470, 74 + 24 * i, 106, 20, RAISED, 3) + rect(477, 81 + 24 * i, (58, 74, 50, 66, 60)[i], 6, FAINT, 3))
        d.add(rect(584, 74 + 24 * i, 110, 20, AMBER if i == 2 else GONE if i < 2 else RAISED, 3)
              + rect(591, 81 + 24 * i, (54, 70, 62, 76, 50)[i], 6, ONAMBER if i == 2 else '#3a4048' if i < 2 else '#868d96', 3))
    d.add(text(582, 234, 'Interface (Fyne)', 19, INK, 700, 'middle'))
    d.add(text(582, 256, 'steers this player', 16, DIM, 400, 'middle') + text(582, 276, 'or another one', 16, DIM, 400, 'middle'))

    d.add(box(772, 54, 204, 64, 'Player', 'decides, loads, saves', kind='a'))
    d.add(rect(772, 156, 204, 122, '#0c0d0f', 12, EDGE))
    for i, (h, c, w) in enumerate(((13, GONE, 170), (18, '#22262b', 182), (28, AMBER, 188), (18, '#30353c', 182), (13, '#22262b', 170))):
        y = (165, 181, 202, 233, 254)[i]
        d.add(rect(874 - w / 2, y, w, h, c, 5))
    d.add(text(874, 222, 'Walze', 17, ONAMBER, 700, 'middle'))
    d.add(text(874, 302, 'played \u00b7 now \u00b7 next', 16, DIM, 400, 'middle'))

    d.add(box(240, 366, 160, 84, 'Stream', '30 s ahead,', '256 KB blocks'))
    d.add(box(440, 366, 160, 84, 'Decoder', 'beep, FFmpeg,', 'libopusfile'))
    d.add(box(640, 356, 180, 104, 'Engine', 'mixes, fades, swaps', 'songs, never stops', kind='a'))
    d.add(rect(876, 348, 92, 122, '#1f2226', 10, EDGE) + '<circle cx="922" cy="378" r="14" fill="#30353c"%s/>'
          '<circle cx="922" cy="428" r="28" fill="#262a30"%s/>' % (EDGE, EDGE))
    beat = [(t / 2, v) for k in range(12) for t, v in ((2 * k, 'scale(1)'), (2 * k + .25, 'scale(1.25)'), (2 * k + 1, 'scale(1)'))]
    d.add('<g transform="translate(922,428)"><circle r="12" fill="%s" class="%s"/></g>' % (AMBER, d.animate(transform=beat)))

    d.add(text(18, 552, 'Home network', 19, NET, 700) + text(18, 574, 'every player is a', 16, DIM) + text(18, 594, 'source and a remote', 16, DIM))
    d.add(box(240, 530, 160, 64, 'Self-update', 'signed programs', kind='n'))
    d.add(box(440, 530, 160, 64, 'Beacon, HTTP', 'port 47100', kind='n'))
    d.add(box(640, 530, 180, 64, 'Virtual players', 'plan, leader, clock', kind='n'))
    d.add(laptop(872, 528, 100, NETBG) + text(922, 516, 'other players', 16, DIM, 400, 'middle'))
    d.add(text(744, 500, 'plan', 16, NET) + text(752, 328, 'song', 16, AMBER))

    for x, c, s in ((240, AMBER, 'music'), (344, NET, 'home network'), (512, '#a2a8b0', 'data and commands')):
        d.add('<circle cx="%d" cy="658" r="6" fill="%s"/>' % (x, c) + text(x + 14, 664, s, 16, DIM))
    return d


# ------------------------------------------------------- playing the same second

def waves(n, seed, loud=8):
    """Bars of a song, one every 8 px, with a beat every loud bars."""
    r, out = random.Random(seed), []
    for i in range(n):
        h = 21 if i % loud == 0 else 4 + 9 * r.random()
        out.append('M%d,%sv%s' % (i * 8, num(-h), num(2 * h)))
    return ''.join(out)


def sync():
    """virtual/leader.go (lead times), clock.go (burstSize), audio/lane.go
    (maxCorrection, jumpOver). One lane shows about 300 ms, slowed down."""
    PRESS, START, CLOCK, SMALL, JUMP, LOOP = 1.2, 3.6, 6, 13, 19, 25
    d = board('sync', LOOP, 15, 'How three players play the same second. The leader turns a press into a plan. Every member '
              'measures the leader\u2019s clock. A song a little off is played up to 0.2 % faster or slower, one more than '
              '30 ms off jumps.', h=500)
    d.add('<g class="%s">' % d.animate(opacity=[(0, 0), (.3, 1), (LOOP - .3, 1), (LOOP, 0)]))

    # The plan.
    d.add(rect(20, 20, 792, 96, BG, 10) + text(36, 48, 'The plan', 19, INK, 700) + text(120, 48, 'in the time of Kitchen\u2019s clock', 16, DIM))
    X, W, CUT = 36, 760, 500
    plan = during(d, (PRESS + .6, LOOP), fade=.3)
    group(d, plan, rect(X, 62, CUT, 38, AMBER, 6), rect(X + CUT + 2, 62, W - CUT - 2, 38, AMBERBG, 6, ' stroke="%s" stroke-width="1.5"' % AMBER),
          text(X + 14, 87, 'Desert Radio', 18, ONAMBER, 700), text(X + CUT - 12, 87, 'from 20:15:01', 16, ONAMBER2, 400, 'end'),
          text(X + CUT + 16, 87, 'Paper Boats', 18, AMBER2, 700), text(X + W - 12, 87, 'from 20:18:30', 16, DIM, 400, 'end'))

    # The lanes.
    LX, LW, rows = 226, 586, (174, 254, 334)
    d.defs.append('<clipPath id="lanes"><rect x="%d" y="130" width="%d" height="250"/></clipPath>' % (LX, LW))
    d.defs.append('<path id="song" d="%s" stroke-width="4" stroke-linecap="round" fill="none"/>' % waves(292, 5))
    lanes = during(d, (0, CLOCK), (CLOCK + 7, LOOP), fade=.3)
    d.add('<g class="%s">' % lanes)
    SPEED = 60
    run = d.animate(transform=[(0, at(0, 0)), (LOOP, at(-SPEED * LOOP, 0))])
    heard = d.animate(opacity=[(START, .16), (START + .15, 1)])
    for i, y in enumerate(rows):
        d.add(rect(LX, y - 33, LW, 66, BG, 8))
        d.add('<g clip-path="url(#lanes)"><g class="%s">' % heard)
        use = '<g transform="translate(%d,%d)"><g class="%s"><use href="#song" stroke="%s"/></g></g>'
        if i == 1:                           # a little late, caught up with
            d.add('<g class="%s">' % d.animate(transform=[(0, at(0, 0)), (CLOCK + 1, at(0, 0)), (CLOCK + 1.1, at(26, 0)), (SMALL + 1.2, at(26, 0)), (SMALL + 4.6, at(0, 0))]))
            d.add(use % (LX, y, run, AMBER) + '</g>')
        elif i == 2:                         # far off: the old place fades out, the new one in
            d.add('<g class="%s">' % d.animate(opacity=[(0, 1), (JUMP - .2, 1), (JUMP + .3, 0), (JUMP + 1.9, 0), (JUMP + 2.4, 1)]))
            d.add(use % (LX, y, run, AMBER) + '</g>')
            d.add('<g class="%s">' % d.animate(opacity=[(JUMP - .2, 0), (JUMP + .3, 1), (JUMP + 1.9, 1), (JUMP + 2.4, 0)]))
            d.add(use % (LX + 90, y, run, RED) + '</g>')
        else:
            d.add(use % (LX, y, run, AMBER))
        d.add('</g></g>')
    NOW = LX + 292
    d.add('<path d="M%d,136V372" stroke="#fff" stroke-width="2" stroke-opacity=".75"/>' % NOW)
    d.add(text(NOW, 396, 'heard now', 16, INK, 400, 'middle'))

    def tag(y, color, s, *span):
        w = 8.6 * len(s) + 24
        group(d, during(d, span, fade=.2), rect(LX + LW - w - 8, y - 15, w, 30, BG, 15, ' stroke="%s" stroke-width="1.5"' % color),
              text(LX + LW - w / 2 - 8, y + 5.5, s, 16, color, 600, 'middle'))
    tag(rows[1], AMBER, '13 ms late: 0.2 % faster', SMALL + .6, SMALL + 4.6)
    tag(rows[1], INK, 'in sync', SMALL + 4.8, LOOP)
    tag(rows[2], RED, '45 ms late: jumps', JUMP + .3, JUMP + 2.1)
    tag(rows[2], INK, 'in sync', JUMP + 2.4, LOOP)
    d.add('</g>')

    # The clock: eight questions there and back, the quickest counts.
    group_at = during(d, (CLOCK + .3, CLOCK + 6.9), fade=.3)
    d.add('<g class="%s">' % group_at)
    top, low = rows[1] - 52, rows[1] + 76
    d.add(rect(LX, 141, LW, 226, BG, 8))
    d.add('<path d="M%d,%dh%dM%d,%dh%d" stroke="%s" stroke-width="2"/>' % (LX + 20, top, LW - 40, LX + 20, low, LW - 40, FAINT))
    d.add(text(LX + 20, top - 10, 'Laptop asks: what time is it?', 16, DIM) + text(LX + 20, low + 24, 'Kitchen answers with its own time', 16, DIM))
    trips = (18, 11, 26, 9, 4, 15, 21, 12)   # ms, there and back
    x = LX + 34
    for k, ms in enumerate(trips):
        t, w, best = CLOCK + .8 + k * .42, 14 + ms * 1.75, ms == min(trips)
        color = AMBER if best else NET
        length = 2 * math.hypot(w / 2, low - top)
        c = d.animate(stroke_dashoffset=[(t, num(length)), (t + .4, '0')])
        shade = d.animate(opacity=[(CLOCK + 4.5, 1), (CLOCK + 4.9, 1 if best else .3)])
        d.add('<g class="%s"><path d="M%s,%dL%s,%dL%s,%d" fill="none" stroke="%s" stroke-width="%s" stroke-linejoin="round" stroke-dasharray="%s" class="%s"/></g>' % (
            shade, num(x), top, num(x + w / 2), low, num(x + w), top, color, 4 if best else 2.5, num(length), c))
        if best:
            group(d, during(d, (CLOCK + 4.5, CLOCK + 7), fade=.2), rect(x + w / 2 - 82, 236, 164, 32, BG, 16, ' stroke="%s" stroke-width="1.5"' % AMBER),
                  text(x + w / 2, 257.5, 'quickest: it counts', 16, AMBER, 600, 'middle'))
        x += w + 26
    d.add('</g>')

    # Who they are.
    for i, (y, name, sub) in enumerate(zip(rows, ('Kitchen', 'Laptop', 'Phone'), ('leads', 'member', 'member'))):
        d.add((panel(28, y - 22, 70), laptop(24, y - 22, 78), phone(48, y - 28, 30))[i])
        d.add(text(116, y - 1, name, 19, INK, 700) + text(116, y + 21, sub, 16, AMBER if i == 0 else DIM))
    touch(d, [(PRESS, 63, rows[2])])
    packet(d, PRESS + .1, PRESS + .6, (63, rows[2]), (63, rows[0]))
    for y in rows[1:]:
        packet(d, PRESS + 1, PRESS + 1.6, (63, rows[0]), (63, y), AMBER)
    d.add('</g>')
    steps(d, 448, [
        (0, CLOCK, 'A press becomes a plan', 'Which song, from when. Up to 1 s ahead, so that everyone can load it.'),
        (CLOCK, SMALL, 'Every member measures the leader\u2019s clock', '8 questions every 2 s. The answer that came back quickest is the most exact.'),
        (SMALL, JUMP, 'A little off: faster or slower', 'By 0.2 % at most. Nobody hears it.'),
        (JUMP, LOOP, 'More than 30 ms off: a jump', 'Crossfaded, to where the others are.')])
    return d


def turns(d, ramp=.25, **props):
    """A class whose properties change at given seconds and stay until the
    next: turns(d, fill=[(0, RAISED), (4, AMBER)])."""
    out = {}
    for prop, marks in props.items():
        pts = [marks[0]]
        for t, v in marks[1:]:
            if v != pts[-1][1]:
                pts += [(max(t, pts[-1][0] + .001), pts[-1][1]), (max(t, pts[-1][0]) + ramp, v)]
        out[prop] = pts
    return d.animate(**out)


def sweep(d, t0, t1, pose):
    """Points of an even movement, pose(0..1) from t0 to t1, with one at the
    moment that stands still: without motion a drawing shows the last point
    before it."""
    u = (d.still - t0) / (t1 - t0)
    return [(t0, pose(0))] + ([(d.still, pose(u))] if 0 < u < 1 else []) + [(t1, pose(1))]


def fresh(d):
    """Opens a group that goes dark where the loop begins again."""
    d.add('<g class="%s">' % d.animate(opacity=[(0, 0), (.3, 1), (d.loop - .3, 1), (d.loop, 0)]))


def pill(x, y, s, color, fill=BG, ink=None):
    """A word in a rounded frame, x its middle."""
    w = 8.8 * len(s) + 24
    return rect(x - w / 2, y - 15, w, 30, fill, 15, ' stroke="%s" stroke-width="1.5"' % color) + text(x, y + 5.5, s, 16, ink or color, 600, 'middle')


# ----------------------------------------------------------------------- fades

def fades():
    """audio/engine.go: FadeSwitch, FadeResume. The fades are drawn longer
    than the music between them, or 0.5 s could not be seen."""
    LOOP, TAP, DOUBLE, OVER, BACK, END = 20, 3, 8, 12, 14.4, 17
    d = board('fades', LOOP, 13.2, 'Every switch is a crossfade. A song tapped starts at full volume while the old one fades '
              'out under it. After a double tap the interrupted song is kept and fades back in over 4 seconds. At the end of a '
              'song the next one begins within the same buffer.', h=460)
    X0, X1, ROW = 196, 806, 78
    x = lambda t: X0 + (X1 - X0) * t / LOOP
    OUT = .9                                 # how wide 0.5 s is drawn
    songs = (('Low Tide', 'plays', lambda t: 1 if t < TAP else max(0, 1 - (t - TAP) / OUT) ** 2, AMBER),
             ('Desert Radio', 'tapped', lambda t: 0 if t < TAP or t >= END else 1 if t < DOUBLE else max(0, 1 - (t - DOUBLE) / OUT) ** 2
              if t < OVER else min(1, (t - OVER) / (BACK - OVER)) ** 2, AMBER),
             ('Blue Hour', 'double tapped', lambda t: 1 if DOUBLE <= t < OVER else 0, AMBER2),
             ('Paper Boats', 'loaded ahead', lambda t: 1 if t >= END else 0, NET))
    for i, (name, how, gain, color) in enumerate(songs):
        y = 22 + ROW * i
        d.add(text(24, y + 32, name, 19, INK, 700) + text(24, y + 54, how, 16, DIM))
        d.add(rect(X0, y, X1 - X0, ROW - 12, BG, 6))
        ts = sorted({0, LOOP, *[k / 10 for k in range(LOOP * 10)], *[v - .001 for v in (TAP, DOUBLE, OVER, END)]})
        top = [(x(t), y + ROW - 14 - (ROW - 20) * gain(t)) for t in ts]
        path = 'L'.join('%s,%s' % (num(a), num(b)) for k, (a, b) in enumerate(top)
                        if not 0 < k < len(top) - 1 or not top[k - 1][1] == b == top[k + 1][1])
        # What is still to come is dim; the sweep lights it up.
        shape = 'M%sL%s,%dL%s,%dz' % (path, num(X1), y + ROW - 14, num(X0), y + ROW - 14)
        d.add('<path d="%s" fill="%s" fill-opacity=".22"/><g clip-path="url(#past)"><path d="%s" fill="%s"/></g>' % (shape, color, shape, color))
    d.defs.append('<clipPath id="past"><rect x="%d" y="0" width="%d" height="400" class="%s"/></clipPath>' % (
        X0, X1 - X0, d.animate(transform=sweep(d, 0, LOOP, lambda u: at((X0 - X1) * (1 - u), 0)))))
    for t, s, row in ((TAP, '0.5 s', 0), (DOUBLE, '0.5 s', 1)):
        d.add(text(x(t + OUT) + 4, 22 + ROW * row + 26, s, 16, INK))
    d.add(text(x(OVER) - 4, 22 + ROW + 26, '4 s', 16, INK, 400, 'end'))
    d.add(text(x(10), 22 + ROW + 54, 'waits', 16, DIM, 400, 'middle'))
    for t in (TAP, DOUBLE, OVER, END):
        d.add('<path d="M%s,16V328" stroke="%s" stroke-dasharray="3 5"/>' % (num(x(t)), FAINT))
    d.add('<path d="M%d,16V328" stroke="#fff" stroke-width="2" class="%s"/>' % (X0, d.animate(transform=sweep(d, 0, LOOP, lambda u: at((X1 - X0) * u, 0)))))
    steps(d, 390, [
        (0, TAP, 'One endless streamer', 'The engine mixes every song that sounds. The sound card never runs dry.'),
        (TAP, DOUBLE, 'Tap: the new song is there at once', 'At full volume. The old one fades out under it.'),
        (DOUBLE, OVER, 'Double tap: the old song waits', 'It fades out the same way and keeps its place.'),
        (OVER, END, 'It comes back over 4 s', 'From where it went quiet.'),
        (END, LOOP, 'The song ends: no gap', 'The next one begins within the same buffer.')])
    return d


# --------------------------------------------------------------------- silence

def silence():
    """audio/silence.go: silenceDBFS, silenceBlock."""
    MEASURE, CUT, LOOP = 4, 8, 13
    d = board('silence', LOOP, 6, 'Silence at both ends of a song is measured in blocks of 10 ms and cut: the next song begins '
              'where the last one has faded away.', h=400)
    fresh(d)
    N, X, BW, MID, AMP = 48, 32, 8, 160, 82
    r = random.Random(3)
    one, two = [], []
    for i in range(N):                       # the first dies away, the second begins softly
        u = i / (N - 1)
        one.append(.02 if u > .8 else (.45 + .35 * abs(math.sin(u * 8))) * (.65 + .35 * r.random()) * min(1, (.86 - u) * 5))
        two.append(.02 if u < .2 else (.45 + .4 * abs(math.cos(u * 9))) * (.65 + .35 * r.random()) * min(1, (u - .14) * 6))
    quiet1 = next(i for i in range(N) if one[i] < .03)
    quiet2 = next(i for i in range(N) if two[i] > .03)
    gone = d.animate(opacity=[(CUT, 1), (CUT + .5, 0)])
    d.defs.append('<pattern id="hatch" width="7" height="7" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">'
                  '<path d="M0,0V7" stroke="%s" stroke-width="2" stroke-opacity=".55"/></pattern>' % RED)
    d.add(rect(20, 20, 792, 280, BG, 10))
    X2 = X + N * BW
    marks = during(d, (MEASURE + 1.4, CUT), fade=.4)
    group(d, marks, *['<rect x="%s" y="%d" width="%s" height="%d" fill="url(#hatch)"/>' % (num(a), MID - AMP - 8, num(b - a), 2 * AMP + 16)
                      for a, b in ((X + quiet1 * BW, X2), (X2, X2 + quiet2 * BW))])

    def bars(amps, x0, color, quiet):
        for part, cls in ((False, ''), (True, gone)):
            path = ''.join('M%s,%sv%s' % (num(x0 + i * BW + 4), num(MID - max(1.5, a * AMP)), num(2 * max(1.5, a * AMP)))
                           for i, a in enumerate(amps) if quiet(i) == part)
            d.add('<path d="%s" stroke="%s" stroke-width="5" stroke-linecap="round" class="%s"/>' % (path, FAINT if part else color, cls))
    d.add(text(X + 4, 50, 'Low Tide', 19, INK, 700))
    bars(one, X, AMBER, lambda i: i >= quiet1)
    shift = -(N - quiet1 + quiet2) * BW
    d.add('<g class="%s">' % d.animate(transform=glide([(CUT + .5, 0, 0), (CUT + 1.6, shift, 0)], 12)))
    d.add(text(X2 + quiet2 * BW, 50, 'Paper Boats', 19, INK, 700))
    bars(two, X2, NET, lambda i: i < quiet2)
    d.add('</g>')
    level = during(d, (MEASURE, CUT), fade=.3)
    group(d, level, '<path d="M%d,%dH%d" stroke="%s" stroke-width="1.5" stroke-dasharray="5 5"/>' % (X, MID - 8, X + 2 * N * BW, RED),
          text(X2, MID - 18, '\u221250 dBFS', 16, RED, 600, 'middle'))
    d.add('<path d="M%d,%dV%d" stroke="#fff" stroke-width="2" class="%s %s"/>' % (
        X, MID - AMP - 8, MID + AMP + 8, during(d, (MEASURE, MEASURE + 1.8)), d.animate(transform=[(MEASURE, at(0, 0)), (MEASURE + 1.8, at(2 * N * BW, 0))])))
    group(d, marks, text(X + quiet1 * BW - 8, 284, 'audio_end_ms', 16, AMBER2, 400, 'end', 'm'), text(X2 + quiet2 * BW + 8, 284, 'audio_start_ms', 16, NET, 400, 'start', 'm'),
          '<path d="M%s,%dV290M%s,%dV290" stroke="%s" stroke-width="2"/>' % (num(X + quiet1 * BW), MID - AMP - 8, num(X2 + quiet2 * BW), MID - AMP - 8, INK))
    d.add('</g>')
    steps(d, 342, [
        (0, MEASURE, 'Two songs as they are', 'One dies away, the other begins with nothing. That would be a pause.'),
        (MEASURE, CUT, 'Measured once', 'In blocks of 10 ms. The bounds are kept in the database.'),
        (CUT, LOOP, 'Cut while playing', 'The files stay as they are.')])
    return d


# --------------------------------------------------------------- reading ahead

def ahead():
    """stream/stream.go: blockSize, keepBehind, keepSpare, aheadTime. A song
    of 36 blocks; one block is about 6 s of music, so 5 are 30 s."""
    N, AHEAD, BEHIND, SEC, STALL, STUCK = 36, 5, 2, .62, 17, 2.9
    OPEN = 1.6
    LOOP = 28
    d = board('ahead', LOOP, 9, 'A song is read in blocks of 256 KB, about 30 seconds ahead of what is heard. When the share '
              'stops answering, the music goes on from memory until the share is back.', h=390)
    fresh(d)
    # Played through once in steps of 20 ms; every block notes its changes.
    looks = [[(0, 'far')] for _ in range(N)]
    fuel = [(0, 0)]
    pos, have, loading, since, tried = 0.0, {}, None, 0, 0
    DT = .02
    for k in range(int(LOOP / DT)):
        t = k * DT
        cur = int(pos)
        if t >= OPEN and pos < N and min(cur, N - 1) in have:
            pos = min(N, pos + DT / SEC)
        if loading is None and pos < N:
            # A decoder looks at the end of the file when it opens it.
            want = [0, N - 1] if t < OPEN else []
            want += range(cur, min(cur + AHEAD + 1, N))
            loading = next((i for i in want if i not in have), None)
            since = t
            if loading is not None:
                looks[loading].append((t, 'load'))
        elif loading is not None:
            if loading == STALL and tried == 0:
                if t - since > STUCK:
                    tried = 1
                    since = t
                    looks[loading].append((t, 'load'))
                elif t - since > .5 and looks[loading][-1][1] == 'load':
                    looks[loading].append((t, 'fail'))
                    fail = t
            elif t - since > (.35 if t < OPEN else .16):
                have[loading] = t
                looks[loading].append((t, 'have'))
                loading = None
        for i in list(have):
            if i < cur - BEHIND:
                del have[i]
                looks[i].append((t, 'gone'))
        i = cur
        while i in have:
            i += 1
        if k % 5 == 0:
            fuel.append((t, round(max(0, min(1, (i - pos) / (AHEAD + 1))), 3)))
    back = fail + STUCK - .5
    BX, BW, BY = 24, 21.8, 92
    color = {'far': RAISED, 'load': AMBERDIM, 'have': AMBER, 'fail': RED, 'gone': GONE}
    for i, marks in enumerate(looks):
        d.add('<rect x="%s" y="%d" width="%s" height="58" rx="4" class="%s"/>' % (
            num(BX + i * BW), BY, num(BW - 3), turns(d, .12, fill=[(t, color[s]) for t, s in marks])))
    end = OPEN + N * SEC
    d.add('<g class="%s"><path d="M0,78V164" stroke="#fff" stroke-width="3"/><path d="M-8,68h16l-8,12z" fill="#fff"/></g>' % (
        d.animate(transform=sweep(d, OPEN, end, lambda u: at(BX + N * BW * u, 0)))))
    d.add(text(24, 44, 'Desert Radio', 19, INK, 700) + text(156, 44, 'on smb://nas/Music, in blocks of 256 KB', 16, DIM))
    for i, (c, s) in enumerate(((AMBER, 'in memory'), (AMBERDIM, 'being read'), (RED, 'no answer'), (GONE, 'let go'))):
        x = 24 + 150 * i
        d.add(rect(x, 180, 16, 16, c, 3, ' stroke="#3a4048"' if c == GONE else '') + text(x + 24, 194, s, 16, DIM))
    # How far ahead, as a gauge.
    d.add(text(24, 246, 'Read ahead', 17, INK, 600) + rect(140, 230, 560, 22, BG, 11))
    slim = [p for k, p in enumerate(fuel) if k in (0, len(fuel) - 1) or abs(p[1] - fuel[k - 1][1]) > .004 or abs(fuel[k + 1][1] - p[1]) > .004]
    d.add('<clipPath id="tank"><rect x="140" y="230" width="560" height="22" rx="11"/></clipPath><g clip-path="url(#tank)">'
          '<g transform="translate(140,230)"><rect width="560" height="22" fill="%s" class="%s"/></g></g>' % (
              AMBER, d.animate(transform=[(t, 'scale(%s,1)' % num(v)) for t, v in slim[::2]])))
    d.add(text(714, 247, 'about 30 s', 16, DIM))
    d.add('</g>')
    steps(d, 316, [
        (0, OPEN + 1.4, 'Opening a song', 'Decoders look at the end of the file first. That block stays.'),
        (OPEN + 1.4, fail, 'Read while it plays', '30 s ahead, and a little behind for short jumps. A long mix needs no more memory.'),
        (fail, back, 'The share stops answering', 'The reader tries again. The music goes on from memory.'),
        (back, back + 3.5, 'It is back', 'The gap is filled at network speed. Nobody heard anything.'),
        (back + 3.5, LOOP, 'To the end', 'The next song is open and measured by then.')])
    return d


# ------------------------------------------------------------------- starving

def starving():
    """stream/stream.go: starveBelow, starveWindow; player/starve.go;
    source/unreliable.go: UnreliableFor."""
    LEAVE, LOW, SKIP, LOOP = 4, 9.4, 13.4, 18
    d = board('starving', LOOP, 11, 'A guest leaves with the phone whose song is playing. The music read ahead shrinks. Below 10 '
              'seconds the player goes back to the song before, and skips the songs of the phone for 30 seconds.', h=470)
    fresh(d)
    # The house, and the phone that leaves it.
    d.add('<path d="M36,268V112L236,36L436,112V268z" fill="%s"/><path d="M36,268V112L236,36L436,112V160" fill="none" stroke="#454c55" stroke-width="3" stroke-linejoin="round"/>' % BG)
    d.add('<path d="M20,269H812" stroke="#3a4048" stroke-width="3"/>')
    d.add(rect(76, 128, 206, 116, '#0b0c0d', 8, EDGE) + '<path d="M150,246h58l10,22h-78z" fill="#3a4048"/>')
    other, own = during(d, (0, LOW), fade=.3), during(d, (LOW, LOOP), fade=.3)
    group(d, other, text(179, 172, 'Moth', 22, INK, 700, 'middle'), text(179, 196, 'from the phone', 16, NET, 400, 'middle'))
    group(d, own, text(179, 172, 'Desert Radio', 22, INK, 700, 'middle'), text(179, 196, 'goes on at 1:12', 16, AMBER, 400, 'middle'))
    d.add(rect(94, 216, 170, 8, RAISED, 4))
    d.add('<g transform="translate(94,216)"><rect width="170" height="8" rx="4" fill="%s" class="%s"/></g>' % (AMBER, d.animate(
        transform=[(0, 'scale(.3,1)'), (LOW, 'scale(.42,1)'), (LOW + .2, 'scale(.35,1)'), (LOOP, 'scale(.45,1)')])))
    walk = [(LEAVE - 1, 340, 196), (LEAVE + 3.4, 742, 196)]
    d.add('<g class="%s">%s</g>' % (d.animate(transform=glide(walk, 12)), phone(0, 0, 38, NETBG)))
    d.add(text(760, 180, 'Phone', 16, DIM, 400, 'middle', during(d, (LEAVE + 3.4, LOOP), fade=.4)))
    d.add('<g class="%s">' % d.animate(opacity=[(LEAVE - .6, 1), (LEAVE + .3, 0)]))
    dots(d, [(340, 226), (284, 186)], AMBER, 3, 1)
    d.add('</g>')
    group(d, during(d, (SKIP, LOOP), fade=.3), pill(690, 142, 'skipped for 30 s', RED))
    # The gauge.
    d.add(text(24, 318, 'Read ahead', 17, INK, 600) + rect(140, 302, 560, 22, BG, 11))
    tank = [(0, 1), (LEAVE + .2, 1), (LOW, .3), (LOW + .1, .3), (LOW + .5, 1)]
    d.add('<clipPath id="tank"><rect x="140" y="302" width="560" height="22" rx="11"/></clipPath><g clip-path="url(#tank)"><g transform="translate(140,302)">'
          '<rect width="560" height="22" class="%s"/></g></g>' % d.animate(
              transform=[(t, 'scale(%s,1)' % num(v)) for t, v in tank],
              fill=[(LEAVE + .2, AMBER), (LOW - 1, AMBER), (LOW - .3, RED), (LOW + .1, RED), (LOW + .4, AMBER)]))
    d.add('<path d="M%s,294v38" stroke="#fff" stroke-width="2"/>' % num(140 + 560 / 3) + text(140 + 560 / 3, 350, '10 s', 16, DIM, 400, 'middle')
          + text(714, 319, '30 s', 16, DIM))
    d.add('</g>')
    steps(d, 398, [
        (0, LEAVE, 'Kitchen plays a song of the guest\u2019s phone', 'Read over the network as it plays, 30 s ahead.'),
        (LEAVE, LOW, 'The guest leaves', 'Nothing arrives any more. The music goes on from memory.'),
        (LOW, SKIP, 'Under 10 s and shrinking: starving', 'Back to the song before, where it was. No silence.'),
        (SKIP, LOOP, 'The phone\u2019s songs are passed over', 'For 30 s. A tap on one tries it all the same.')])
    return d


# ---------------------------------------------------------------------- radio

def radio():
    """audio/live.go: liveAhead, liveIdle. The ring runs at twice the speed:
    a field is 0.25 s."""
    N, LOOP, DRY, BACK, PAUSE, PLAY = 40, 25, 8, 14.4, 17.4, 21
    d = board('radio', LOOP, 6, 'A radio station: the network fills a ring of 10 seconds, the engine reads from it. When the '
              'network stalls the ring runs dry and the engine plays silence. A pause hangs up, and play is live again.', h=440)
    fresh(d)
    cx, cy, r1, r2 = 416, 172, 92, 126
    w = r = 0.0
    lit = [[(0, 0)] for _ in range(N)]
    hand, pen, full, DT = [(0, 0)], [(0, 0)], [], .05
    for k in range(int(LOOP / DT)):
        t = k * DT
        write, read = 0, 8
        if t < 1:
            read = 0
        elif t < DRY or BACK <= t < PAUSE or t >= PLAY + .5:
            write = 26 if w - r < N - 2 else 8
        if t < 1.8 or PAUSE <= t < PLAY + 1.1:
            read = 0
        if PAUSE + .9 <= t < PLAY + .5:      # nobody listens for over a second
            w = r
        r = min(w, r + read * DT)
        w = min(w + write * DT, r + N - 1)
        full.append((t, (w - r) / 4))
        for i in range(N):
            on = int((i - int(r)) % N < w - int(r) and w - r > .3)
            if lit[i][-1][1] != on:
                lit[i].append((t, on))
        if k % 4 == 0:
            hand.append((t, r / N * 360))
            pen.append((t, w / N * 360))
    p = lambda rad, a: '%s,%s' % (num(cx + rad * math.cos(a)), num(cy + rad * math.sin(a)))
    for i in range(N):
        a0, a1 = ((i + e) / N * 2 * math.pi - math.pi / 2 for e in (.08, .92))
        d.add('<path d="M%sA%d,%d 0 0 1 %sL%sA%d,%d 0 0 0 %sz" class="%s"/>' % (
            p(r2, a0), r2, r2, p(r2, a1), p(r1, a1), r1, r1, p(r1, a0),
            turns(d, .08, fill=[(t, AMBER if on else RAISED) for t, on in lit[i]])))

    def pointer(track, color, tip):
        slim = [q for k, q in enumerate(track) if k in (0, len(track) - 1)
                or abs((track[k + 1][1] - q[1]) - (q[1] - track[k - 1][1])) > .5]
        c = d.animate(transform=[(t, 'rotate(%sdeg)' % num(a)) for t, a in slim])
        d.add('<g transform="translate(%d,%d)"><g class="%s"><path d="M0,%dV%d" stroke="%s" stroke-width="4" stroke-linecap="round"/><circle cy="%d" r="6" fill="%s"/></g></g>' % (
            cx, cy, c, -r1 + 4, -r2 - 8, color, tip, color))
    pointer(pen, NET, -r2 - 10)
    pointer(hand, '#ffffff', -r1 + 4)
    # Seconds in the ring.
    spans, last = {}, None
    for t, f in full:
        s = 'silence' if DRY < t < BACK + .2 and f < .1 else '%d s' % round(f)
        if s != last:
            if last is not None:
                spans[last][-1][1] = t
            spans.setdefault(s, []).append([t, LOOP])
            last = s
    for s, sp in spans.items():
        d.add(text(cx, cy + 8, s, 30, RED if s == 'silence' else INK, 700, 'middle', during(d, *map(tuple, sp))))
    d.add(text(cx, cy + 34, 'of 10 s', 16, DIM, 400, 'middle'))

    # What comes in, and what goes out.
    comes = d.animate(opacity=[(0, 0), (.4, 0), (.5, 1), (DRY, 1), (DRY + .2, 0), (BACK - .2, 0), (BACK, 1), (PAUSE + .9, 1), (PAUSE + 1.1, 0), (PLAY, 0), (PLAY + .3, 1)])
    d.add('<path d="M66,250l22,-120l22,120M73,212h30M78,184h20" fill="none" stroke="%s" stroke-width="4" stroke-linejoin="round"/><circle cx="88" cy="122" r="7" fill="%s"/>' % (DIM, NET))
    d.add(text(88, 278, 'Station', 17, INK, 600, 'middle'))
    line(d, [(122, 172), (276, 172)], NET)
    dots(d, [(122, 172), (276, 172)], NET, 3, 1, cls=comes)
    d.add(rect(146, 146, 104, 52, NETBG, 8, ' stroke="#2f566b" stroke-width="1.5"') + text(198, 168, 'read in Go,', 15, INK, 400, 'middle') + text(198, 187, 'FFmpeg', 15, INK, 400, 'middle'))
    goes = d.animate(opacity=[(0, 0), (1.7, 0), (1.8, 1), (PAUSE, 1), (PAUSE + .1, 0), (PLAY + 1, 0), (PLAY + 1.1, 1)])
    line(d, [(556, 172), (700, 172)], AMBER)
    dots(d, [(556, 172), (700, 172)], AMBER, 3, 1, cls=goes)
    d.add(rect(580, 146, 92, 52, AMBERBG, 8, ' stroke="%s" stroke-width="1.5"' % AMBERDIM) + text(626, 178, 'Engine', 17, INK, 600, 'middle'))
    d.add(rect(706, 112, 80, 122, '#1f2226', 10, EDGE) + '<circle cx="746" cy="140" r="12" fill="#30353c"%s/><circle cx="746" cy="190" r="26" fill="#262a30"%s/>' % (EDGE, EDGE))
    d.add('<circle cx="746" cy="190" r="10" class="%s"/>' % turns(d, fill=[(0, FAINT), (1.8, AMBER), (DRY + 4.7, FAINT), (BACK + .2, AMBER), (PAUSE, FAINT), (PLAY + 1.1, AMBER)]))
    d.add('</g>')
    steps(d, 370, [
        (0, DRY, 'The network writes, the engine reads', 'A station connects only when it is first read.'),
        (DRY, BACK, 'The network stalls', 'The ring runs dry, and the engine plays silence. It never waits for the network.'),
        (BACK, PAUSE, 'It is back', 'The ring fills up again.'),
        (PAUSE, PLAY, 'Pause', 'Not read for over 1 s: it hangs up and drops what it had.'),
        (PLAY, LOOP, 'Play', 'Connected anew, and live.')])
    return d


# ----------------------------------------------------------------------- scan

def scan():
    """scan/scan.go, db/scan.go: BeginFolder, Touch, Put, Sweep."""
    FIRST, STEP, LOOP = 2.6, 1.9, 17
    SWEEP = FIRST + 5 * STEP
    d = board('scan', LOOP, 11.5, 'A scan gives every file it finds its own number. A changed file is read again, a new one is '
              'added. In the end every song that still has the old number is deleted.', h=452)
    fresh(d)
    rows = [('Blue Hour.flac', 'same'), ('Desert Radio.mp3', 'same'), ('Last Tram.mp3', 'gone'), ('Low Tide.opus', 'new'),
            ('Moth.m4a', 'changed')]
    d.add(rect(20, 20, 380, 320, BG, 10) + rect(432, 20, 380, 320, BG, 10))
    d.add(text(40, 52, 'smb://nas/Music', 18, INK, 700) + text(380, 52, 'on the share', 16, DIM, 400, 'end'))
    d.add(text(452, 52, 'tracks', 18, INK, 700) + text(792, 52, 'pass', 16, DIM, 400, 'end'))
    for i, (name, how) in enumerate(rows):
        y, t = 72 + 52 * i, FIRST + STEP * i
        if how != 'gone':
            d.add(rect(34, y, 352, 44, RAISED) + icon('note', 56, y + 22, 24, DIM) + text(78, y + 28, name, 18))
        else:
            d.add(rect(34, y, 352, 44, 'none', 6, ' stroke="%s" stroke-width="1.5" stroke-dasharray="5 5"' % LINE) + text(78, y + 28, 'no longer there', 16, FAINT))
        # The row in the database.
        see = {'new': [(0, 0), (t, 0), (t + .3, 1)], 'gone': [(0, 1), (SWEEP + 1.4, 1), (SWEEP + 2, 0)]}.get(how, [(0, 1)])
        ground = {'gone': [(0, RAISED), (SWEEP, '#3a1f1b')]}.get(how, [(0, RAISED), (t, AMBERBG)])
        d.add('<g class="%s"><rect x="446" y="%d" width="352" height="44" rx="6" class="%s"/>' % (d.animate(opacity=see), y, turns(d, fill=ground)))
        d.add(text(462, y + 28, name.split('.')[0], 18))
        if how != 'new':
            old = turns(d, fill=[(0, DIM), (t, RED)]) if how == 'gone' else during(d, (0, t))
            d.add(text(782, y + 28, '42', 18, None if how == 'gone' else DIM, 600, 'end', old))
        if how != 'gone':
            d.add(text(782, y + 28, '43', 18, AMBER, 700, 'end', during(d, (t, LOOP))))
        if how in ('new', 'changed'):
            d.add(text(740, y + 28, 'tags read', 16, AMBER2, 400, 'end', during(d, (t + .3, LOOP), fade=.2)))
        d.add('</g>')
        # The scan's eye.
        d.add('<rect x="34" y="%d" width="352" height="44" rx="6" fill="none" stroke="%s" stroke-width="2.5" class="%s"/>' % (y, AMBER, during(d, (t, t + STEP - .1))))
        if how != 'gone':
            packet(d, t, t + .35, (390, y + 22), (442, y + 22), AMBER, 6)
    d.add('</g>')
    steps(d, 382, [
        (0, FIRST, 'Pass 43 begins', 'Every row still has the number of the last pass.'),
        (FIRST, FIRST + 2 * STEP, 'Found, and unchanged', 'Same size and time: the song only gets the new number.'),
        (FIRST + 2 * STEP, FIRST + 3 * STEP, 'Not there', 'Nobody touches the row. It keeps 42.'),
        (FIRST + 3 * STEP, FIRST + 5 * STEP, 'New or changed', 'The tags are read, by 2 readers at most.'),
        (SWEEP, LOOP, 'Sweep', 'What still has 42 goes. A scan that failed halfway sweeps nothing.')])
    return d


# ------------------------------------------------------------------ discovery

def discovery():
    """peer/network.go: beaconEvery, lateAfter; registry.go: offlineAfter;
    netapi/server.go: the paths."""
    ASK, HEAR, STEER, SILENT, LOOP = 5, 9, 14, 19, 32
    d = board('discovery', LOOP, 11, 'Players find each other by a beacon every 5 seconds. A player found is asked over HTTP, '
              'its songs are read and it can be steered. One that is silent for 15 seconds is offline.', h=520)
    fresh(d)
    K, L, P = (150, 210), (416, 104), (690, 216)
    CALLS = (.4, 5.4, 10.4, 15.4)            # Kitchen's; then it is silent
    OFF = CALLS[-1] + 15
    # The beacons' rings, one player after the other.
    for (x, y), t0s in ((K, CALLS), (L, (1.6, 6.6, 11.6, 16.6, 21.6, 26.6)), (P, (2.8, 7.8, 12.8, 17.8, 22.8, 27.8))):
        for j in range(2):
            op, size = [(0, 0)], [(0, 'scale(.2)')]
            for t in t0s:
                t += j * .3
                op += [(t - .01, 0), (t, .85 if t < ASK else .4), (t + 1.3, 0)]
                size += [(t - .01, 'scale(.2)'), (t + 1.3, 'scale(1)'), (t + 1.31, 'scale(.2)')]
            d.add('<g transform="translate(%d,%d)"><circle r="150" fill="none" stroke="%s" stroke-width="2" vector-effect="non-scaling-stroke" class="%s"/></g>' % (
                x, y, NET, d.animate(opacity=op, transform=size)))

    def talk(t0, t1, pts, s, sx, sy, color=NET, back=False, flow=False):
        c = during(d, (t0, t1), fade=.25)
        d.add('<g class="%s">' % c)
        line(d, pts, color, 2.5, tail=back)
        if flow:
            dots(d, pts, color, 4, 1.6)
        d.add(text(sx, sy, s, 16, color, 400, 'middle', 'm') + '</g>')
    talk(ASK, HEAR, [(362, 140), (222, 194)], 'GET /api/info', 262, 136, back=True)
    talk(HEAR, STEER, [(222, 188), (362, 134)], 'GET /api/file', 262, 136, AMBER, flow=True)
    talk(STEER, SILENT, [(662, 252), (222, 252)], 'POST /api/control', 440, 240)
    talk(STEER, SILENT, [(222, 278), (662, 278)], 'GET /api/events', 440, 304, flow=True)
    packet(d, STEER + 1, STEER + 1.8, (662, 252), (222, 252), INK)
    packet(d, STEER + 3, STEER + 3.8, (662, 252), (222, 252), INK)

    fade = turns(d, .6, opacity=[(0, 1), (OFF, .3), (LOOP - .4, .3)])
    d.add('<g class="%s">%s%s</g>' % (fade, rect(80, 166, 140, 86, '#0b0c0d', 8, EDGE), '<path d="M126,254h48l8,12h-64z" fill="#3a4048"/>'))
    d.add('<g class="%s">%s%s%s</g>' % (fade, rect(90, 176, 120, 66, BG, 3), rect(98, 184, 50, 50, RAISED, 3), rect(154, 200, 48, 14, AMBER, 3)))
    d.add(laptop(356, 74, 120) + phone(670, 176, 46))
    d.add(text(150, 294, 'Kitchen', 18, INK, 700, 'middle') + text(416, 172, 'Laptop', 18, INK, 700, 'middle') + text(693, 290, 'Phone', 18, INK, 700, 'middle'))
    group(d, during(d, (HEAR, STEER), fade=.2), pill(584, 104, 'plays Kitchen\u2019s song', AMBER))
    group(d, during(d, (OFF, LOOP), fade=.2), pill(150, 208, 'offline', RED))
    # How long Kitchen has been silent, in real time.
    X0, X1 = 60, 772
    x = lambda s: X0 + (X1 - X0) * s / 16
    d.add(rect(20, 316, 792, 92, BG, 10) + rect(X0, 362, X1 - X0, 6, RAISED, 3))
    grow = [(0, 'scale(%s,1)' % num(4.6 / 15))]
    for t in CALLS:
        grow += [(t - .001, 'scale(%s,1)' % num(5 / 15))] + sweep(d, t, t + 4.9, lambda u: 'scale(%s,1)' % num(u * 4.9 / 15))
    d.add('<g transform="translate(%d,362)"><rect width="%d" height="6" rx="3" fill="%s" class="%s"/></g>' % (
        X0, x(15) - X0, NET, d.animate(transform=grow + [(OFF, 'scale(1,1)')])))
    for s, word in ((0, 'Kitchen\u2019s beacon'), (5, 'next one due'), (7, 'late: asked directly'), (15, 'offline')):
        d.add('<circle cx="%s" cy="365" r="7" class="%s"/>' % (num(x(s)), turns(
            d, .1, fill=[(0, FAINT if s else NET)] + ([(CALLS[-1] + s, RED if s == 15 else NET)] if s else []))))
        near = 8 if s in (0, 7) else 0       # these words begin at their mark
        d.add(text(x(s), 346, '%d s' % s, 16, INK, 700, 'middle') + text(x(s) - near, 393, word, 16, DIM, 400, 'start' if near else 'middle'))
    for t in (7, 9.6, 12.2):
        packet(d, CALLS[-1] + t, CALLS[-1] + t + .8, (362, 140), (222, 194))
    d.add('</g>')
    steps(d, 448, [
        (0, ASK, 'Every player calls every 5 s', 'To the multicast group 239.255.47.100, port 47100.'),
        (ASK, HEAR, 'Found: its port is asked', 'A beacon passes firewalls that stop HTTP. Then its library is copied.'),
        (HEAR, STEER, 'Listening', 'Laptop plays a song of Kitchen. It is read over the network as it plays.'),
        (STEER, SILENT, 'Steering', 'Phone sends commands to Kitchen, and hears of every change there.'),
        (SILENT, LOOP, 'Kitchen is switched off without a word', 'Wi-Fi loses beacons. So a late player is asked before it is given up.')])
    return d


# --------------------------------------------------------------------- leader

def leader():
    """virtual/leading.go: pickLeader; service.go: grace; registry.go:
    offlineAfter."""
    CUT, TAKE, BACK, OUT, HOME, LOOP = 4, 8, 12.4, 17, 21, 26
    d = board('leader', LOOP, 10, 'Who leads a virtual player. The leader is cut off, and another member takes over with a '
              'higher term. Back again, the old leader follows. A phone that led on its own gives way too.', h=470)
    fresh(d)
    xs = (150, 416, 682)
    roles = [  # name, (from second, words, leads)
        ('Kitchen', [(0, 'leads, term 4', 1), (BACK + 1.6, 'follows', 0)]),
        ('Laptop', [(0, 'follows', 0), (TAKE, 'leads, term 5', 1)]),
        ('Phone', [(0, 'follows', 0), (OUT + 1.4, 'leads alone, term 6', 1), (HOME + 1.6, 'follows', 0)])]
    # Who hears whom: the plan goes from the leader to the others.
    def plan(a, b, *spans):
        way = 1 if b > a else -1
        y = 142 if abs(a - b) == 1 else 40
        pts = [(xs[a] + 84 * way, y), (xs[b] - 84 * way, y)] if abs(a - b) == 1 else [(xs[a], 74), (xs[a], y), (xs[b], y), (xs[b], 74)]
        d.add('<g class="%s">' % during(d, *spans, fade=.2))
        line(d, pts, NET, 2)
        dots(d, pts, NET, 3 if abs(a - b) == 1 else 7, 2 if abs(a - b) == 1 else 6.5)
        d.add('</g>')
    plan(0, 1, (0, CUT))
    plan(0, 2, (0, CUT))
    plan(1, 2, (TAKE + .3, OUT), (HOME + 1.6, LOOP))
    plan(1, 0, (BACK + 1.6, LOOP))
    for i, (name, turn) in enumerate(roles):
        x = xs[i]
        if i != 1:
            cut = during(d, (CUT, BACK) if i == 0 else (OUT, HOME), fade=.3)
            group(d, cut, '<rect x="%d" y="62" width="216" height="226" rx="14" fill="none" stroke="%s" stroke-width="2" stroke-dasharray="7 7"/>' % (x - 108, RED),
                  pill(x, 62, 'no network', RED, SURF))
        d.add((panel(x - 62, 98, 124), laptop(x - 66, 102, 132), phone(x - 25, 92, 50))[i])
        d.add(text(x, 214, name, 20, INK, 700, 'middle'))
        for j, (t, words, leads) in enumerate(turn):
            end = turn[j + 1][0] if j + 1 < len(turn) else LOOP
            group(d, during(d, (t, end), fade=.2), pill(x, 248, words, AMBER if leads else FAINT, AMBERBG if leads else BG, AMBER2 if leads else DIM))
        # The music never stops, whoever leads.
        for k in range(5):
            pts = []
            for b in range(LOOP):
                pts += [(b + k * .08, 'scale(1,.35)'), (b + .3 + k * .08, 'scale(1,%s)' % num(.7 + .3 * math.sin(k * 2.1 + b * 1.7))), (b + .8 + k * .08, 'scale(1,.35)')]
            d.add('<g transform="translate(%s,%s)"><rect x="-3" y="-13" width="6" height="26" rx="3" fill="%s" class="%s"/></g>' % (
                num(x + (k - 2) * (7.5 if i == 2 else 11)), num((136, 137, 139)[i]), AMBER, d.animate(transform=pts)))
    d.add('</g>')
    d.add(text(416, 328, 'Not a phone  >  highest term  >  smallest id', 19, INK, 600, 'middle') + text(416, 352, 'who of several leaders stays', 16, DIM, 400, 'middle'))
    steps(d, 398, [
        (0, CUT, 'One member leads', 'It keeps the Walze and sends its plan to the others.'),
        (CUT, TAKE, 'It is cut off', 'Everybody plays the last plan on. After 15 s the leader counts as offline.'),
        (TAKE, BACK, 'Another takes over, one term higher', 'From the state it heard last. A phone leads only if nobody else is there.'),
        (BACK, OUT, 'The old leader is back', 'Term 5 beats term 4: it follows.'),
        (OUT, HOME, 'A phone out of range leads on its own', 'With a term above all it has heard of.'),
        (HOME, LOOP, 'And gives way when it is back', 'Whoever is not a phone goes first, whatever the term.')])
    return d


# -------------------------------------------------------------------- arbiter

def arbiter():
    """virtual/arbiter.go. Its own Walze is one entry of the list."""
    PARTY, GARDEN, STOP, QUIET, LOOP = 3.6, 8, 12.4, 16.6, 21
    d = board('arbiter', LOOP, 10, 'What the speakers of a player play: of the list of what was chosen last, the first entry '
              'that sounds. When it stops, the next one that sounds comes back.', h=430)
    fresh(d)
    d.add(rect(20, 20, 440, 290, BG, 10) + text(40, 54, 'Chosen last', 19, INK, 700) + text(440, 54, 'on Laptop', 16, DIM, 400, 'end'))
    slot = lambda i: 74 + 74 * i
    entries = [  # name, note, places over time, spans it sounds in, spans it is heard here
        ('Laptop\u2019s own Walze', 'Blue Hour', 'computer', [(0, 0), (PARTY, 1), (GARDEN, 2)], [(0, PARTY), (QUIET, LOOP)], [(0, PARTY), (QUIET, LOOP)], '#ffd48a'),
        ('Party', 'Desert Radio', 'note', [(0, 1), (PARTY, 0), (GARDEN, 1)], [(PARTY, QUIET)], [(PARTY, GARDEN), (STOP, QUIET)], AMBER),
        ('Garden', 'Long Grass', 'note', [(0, 2), (GARDEN, 0)], [(GARDEN, STOP)], [(GARDEN, STOP)], NET)]
    for name, song, pic, places, sounds, heard, color in entries:
        path = [(0, 0, slot(places[0][1]))]
        for t, i in places[1:]:
            path += [(t, *path[-1][1:]), (t + .7, 0, slot(i))]
        d.add('<g class="%s">' % d.animate(transform=glide(path)))
        d.add(rect(36, 0, 408, 64, RAISED, 8))
        on = during(d, *heard, fade=.3)
        group(d, on, rect(36, 0, 408, 64, AMBERBG, 8, ' stroke="%s" stroke-width="2"' % color))
        d.add(icon(pic, 64, 32, 28) + text(92, 28, name, 18, INK, 700) + text(92, 50, song, 16, DIM))
        play = during(d, *sounds, fade=.2)
        rest = [(a, b) for a, b in zip([0] + [s[1] for s in sounds], [s[0] for s in sounds] + [LOOP]) if b > a]
        group(d, play, icon('play', 416, 32, 30, color))
        group(d, during(d, *rest, fade=.2), icon('pause', 416, 32, 28, FAINT))
        d.add('</g>')
        # What the speaker plays.
        d.add('<g class="%s">' % during(d, *heard, fade=.4))
        d.add(text(680, 258, song, 22, color, 700, 'middle') + text(680, 284, 'of ' + (name if name != 'Laptop\u2019s own Walze' else 'its own Walze'), 16, DIM, 400, 'middle'))
        for k, r in enumerate((20, 36, 52)):
            pts = [(b * 1.5 + k * .2 + e, v) for b in range(14) for e, v in ((0, .15), (.2, .95), (.95, .15))]
            d.add('<path d="M%s,%sA%d,%d 0 0 1 %s,%s" fill="none" stroke="%s" stroke-width="4" stroke-linecap="round" class="%s"/>' % (
                num(734 + r * .72), num(130 - r * .69), r, r, num(734 + r * .72), num(130 + r * .69), color, d.animate(opacity=pts)))
        d.add('</g>')
    for i, spans in enumerate((((0, STOP),), ((STOP, QUIET),), ((QUIET, LOOP),))):
        y = slot(i) + 32
        way = [(448, y), (530, y), (530, 106), (606, 106)] if i else [(448, y), (606, y)]
        d.add('<g class="%s">' % during(d, *spans, fade=.3))
        line(d, way, AMBER, 2.5)
        dots(d, way, AMBER, 3, 1.5)
        d.add('</g>')
    d.add(rect(618, 40, 104, 180, '#1f2226', 12, EDGE) + '<circle cx="670" cy="82" r="17" fill="#30353c"%s/><circle cx="670" cy="158" r="38" fill="#262a30"%s/><circle cx="670" cy="158" r="13" fill="#3a4048"/>' % (EDGE, EDGE))
    d.add('</g>')
    steps(d, 380, [
        (0, PARTY, 'The own Walze plays', 'Party and Garden are virtual players this laptop is a member of.'),
        (PARTY, GARDEN, 'Play is pressed on Party', 'It goes to the top. The own song is held, and fades like a pause.'),
        (GARDEN, STOP, 'Garden is chosen', 'Party plays on at its other members.'),
        (STOP, QUIET, 'Garden stops', 'The first entry that sounds is Party again.'),
        (QUIET, LOOP, 'Party stops too', 'The own song comes back over 4 s, because it played before.')])
    return d


# --------------------------------------------------------------------- update

def update():
    """update/self.go: quietFor, serveMax; deploy/pi/xinitrc: the trial."""
    OFFER, PASS, WAIT, TRIAL, BAD, LOOP = 3.6, 8.6, 12.6, 17, 21.4, 28
    d = board('update', LOOP, 11, 'A new signed program is put on one Pi. The others hear of it by the beacon, fetch it and '
              'pass it on. A Pi installs it after 5 minutes of quiet, and takes it back out if it does not start.', h=412)
    fresh(d)
    xs = (150, 416, 682)
    for x, name in zip(xs, ('Kitchen', 'Office', 'Bedroom')):
        d.add(panel(x - 62, 78, 124) + text(x, 194, name, 20, INK, 700, 'middle'))

    def card(x, y, s, new):
        return (rect(x - 76, y, 152, 34, AMBER if new else RAISED, 6) + text(x - 62, y + 22.5, s, 16, ONAMBER if new else DIM, 600)
                + (('<path d="M%d,%dl5,6l10,-12" fill="none" stroke="%s" stroke-width="3" stroke-linecap="round"/>' % (x + 46, y + 17, ONAMBER)) if new else ''))
    # What runs, and what waits beneath it.
    d.add(text(24, 232, 'runs', 16, DIM) + text(16, 278, 'fetched', 16, DIM))
    for i, (x, got, goes) in enumerate(zip(xs, (None, OFFER + 2.6, PASS + 2.4), (1.4, TRIAL, TRIAL))):
        if i == 2:
            old, new = during(d, (0, goes), (BAD + 3.4, LOOP), fade=.2), during(d, (goes, BAD + 3.4), fade=.2)
        else:
            old, new = during(d, (0, goes), fade=.2), during(d, (goes, LOOP), fade=.2)
        group(d, old, card(x, 210, 'v1', False))
        group(d, new, card(x, 210, 'v2 signed', True))
        if got:
            group(d, during(d, (got, goes), fade=.2), card(x, 256, 'v2 signed', True))
            group(d, during(d, (0, got), (goes, LOOP), fade=.2), rect(x - 76, 256, 152, 34, 'none', 6, ' stroke="%s" stroke-width="1.5" stroke-dasharray="5 5"' % LINE))
    # The hand that puts it there, the beacon that tells, the download.
    group(d, during(d, (0, 1.4), fade=.2), '<g class="%s">%s</g>' % (d.animate(transform=glide([(0, -240, 0), (1.2, 0, 0)])), card(xs[0], 210, 'v2 signed', True)))
    for x, t0s in ((xs[0], (OFFER, OFFER + 1.2)), (xs[1], (PASS, PASS + 1.2))):
        for t in t0s:
            c = d.animate(opacity=[(t - .01, 0), (t, .8), (t + 1.6, 0)], transform=[(t - .01, 'scale(.15)'), (t + 1.6, 'scale(1)')])
            d.add('<g transform="translate(%d,116)"><circle r="230" fill="none" stroke="%s" stroke-width="2.5" vector-effect="non-scaling-stroke" class="%s"/></g>' % (x, NET, c))
    for a, b, t in ((0, 1, OFFER + 1), (1, 2, PASS + .9)):
        pts = [(xs[a] + 80, 273), (xs[b] - 80, 273)]
        d.add('<g class="%s">' % during(d, (t, t + 1.5), fade=.15))
        line(d, pts, NET, 2.5)
        dots(d, pts, NET, 4, 1)
        d.add('</g>')
    group(d, during(d, (OFFER + 2.6, PASS), fade=.2), pill(xs[1], 56, 'signature good, starts', AMBER))
    for x in xs[1:]:
        group(d, during(d, (WAIT, TRIAL), fade=.2), pill(x, 56, '5 min of quiet', NET))
    group(d, during(d, (TRIAL, BAD), fade=.2), pill(xs[1], 56, 'on trial', AMBER), pill(xs[2], 56, 'on trial', AMBER))
    group(d, during(d, (BAD, LOOP), fade=.2), pill(xs[1], 56, 'runs for 1 min: stays', AMBER))
    for k, word in enumerate(('start 1', 'start 2', 'start 3')):
        group(d, during(d, (BAD + .2 + k * 1.05, BAD + 1.15 + k * 1.05)), pill(xs[2], 56, word + ': crashes', RED))
    group(d, during(d, (BAD + 3.4, LOOP), fade=.1), pill(xs[2], 56, 'start 4: old one back', INK))
    # A light on every screen: the program runs.
    for i, x in enumerate(xs):
        if i == 2:
            flick = [(0, 1), (TRIAL, 1), (TRIAL + .1, .1), (TRIAL + .6, .1), (TRIAL + .7, 1), (BAD, 1)]
            for k in range(3):
                flick += [(BAD + .2 + k * 1.05, .1), (BAD + .3 + k * 1.05, 1), (BAD + .8 + k * 1.05, 1), (BAD + .9 + k * 1.05, .1)]
            flick += [(BAD + 3.4, .1), (BAD + 3.6, 1)]
        else:
            flick = [(0, 1)] if i == 0 else [(0, 1), (TRIAL, 1), (TRIAL + .1, .1), (TRIAL + .6, .1), (TRIAL + .7, 1)]
        d.add('<g class="%s">%s%s</g>' % (d.animate(opacity=flick), rect(x - 34, 98, 68, 8, FAINT, 4), rect(x - 34, 114, 68, 14, AMBER, 4)))
    d.add('</g>')
    steps(d, 340, [
        (0, OFFER, 'A new build is put on one Pi, by hand', 'Its signature covers version, system and content.'),
        (OFFER, PASS, 'The beacon offers it', 'Office fetches it, checks the signature and starts it once with -version.'),
        (PASS, WAIT, 'It is passed on before it is installed', 'A player serves 2 downloads at once.'),
        (WAIT, TRIAL, 'A Pi waits for 5 minutes of quiet', 'A desktop swaps the file at once and uses it from the next start.'),
        (TRIAL, BAD, 'Installed, on trial', 'The player restarts. The old program is kept.'),
        (BAD, LOOP, 'A program that keeps crashing goes', 'The fourth start puts the old one back. This version is never fetched again.')])
    return d


DRAWINGS = [overview, fades, silence, ahead, starving, radio, scan, discovery, sync, leader, arbiter, update]
