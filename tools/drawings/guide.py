# guide.py - the animated pictures of the user guide (docs/usage.md). Drawn by
# make.py; they show the interface at the Pi's 800x480, laid out as
# internal/ui does it, so that the finger can be watched at work.
from kit import *

BROWN = '#5c4316'                            # the tab row, steering another player
ONRED = '#e04f4f'


# --------------------------------------------------------------- shared parts

def during(d, *spans, fade=0):
    """A class that shows something only in these spans of the loop."""
    pts = []
    for t0, t1 in spans:
        pts += [(0, 1)] if t0 <= 0 else [(t0 - .001, 0), (t0 + fade, 1)]
        pts += [(d.loop, 1)] if t1 >= d.loop else [(max(t1 - .001, t0 + fade), 1), (t1 + fade, 0)]
    if pts[0][0] > 0:
        pts = [(0, 0)] + pts
    return d.animate(opacity=pts)


def group(d, cls, *parts):
    d.add('<g class="%s">%s</g>' % (cls, ''.join(parts)))


def rect(x, y, w, h, fill, r=6, more=''):
    return '<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s"%s/>' % (
        num(x), num(y), num(w), num(h), num(r), fill, more)


def at(x, y):
    return 'translate(%spx,%spx)' % (num(x), num(y))


def glide(pts, steps=8):
    """(second, x, y) with a soft start and stop between two points."""
    out = [(pts[0][0], at(*pts[0][1:]))]
    for (t0, x0, y0), (t1, x1, y1) in zip(pts, pts[1:]):
        for j in range(1, steps + 1) if (x0, y0) != (x1, y1) else [steps]:
            e = ease(j / steps, .4, 0, .3, 1)
            out.append((t0 + (t1 - t0) * j / steps, at(x0 + (x1 - x0) * e, y0 + (y1 - y0) * e)))
    return out


def touch(d, path, taps=None):
    """A fingertip: it comes down at the first point of path, (second, x, y),
    and lifts at the last. taps are the seconds that leave a ring; the first
    point without them."""
    t0, t1 = path[0][0], path[-1][0]
    see = d.animate(opacity=[(t0 - .6, 0), (t0 - .25, .6), (t1 + .15, .6), (t1 + .45, 0)])
    move = d.animate(transform=glide(path)) if len(path) > 1 else ''
    still = '' if move else ' transform="translate(%s,%s)"' % (num(path[0][1]), num(path[0][2]))
    press = d.animate(transform=[(t0 - .6, 'scale(1.5)'), (t0 - .05, 'scale(1)'), (t1 + .05, 'scale(1)'), (t1 + .4, 'scale(1.4)')])
    d.add('<g class="%s"%s><g class="%s"><circle r="17" fill="#fff" stroke="#111315" stroke-width="2" class="%s"/></g></g>' % (
        move, still, see, press))
    for t in taps or [t0]:
        ring = d.animate(opacity=[(t - .01, 0), (t, .9), (t + .6, 0)], transform=[(t, 'scale(1)'), (t + .6, 'scale(2.8)')])
        d.add('<g transform="translate(%s,%s)"><circle r="17" fill="none" stroke="#fff" stroke-width="2" class="%s"/></g>' % (
            num(path[0][1]), num(path[0][2]), ring))


def board(name, loop, still, label, w=832, h=592):
    d = Drawing(name, w, h, loop, still, label)
    d.add('<rect width="%d" height="%d" rx="18" fill="%s"/>' % (w, h, SURF))
    return d


def steps(d, y, items):
    """The captions, and a row of dots that says how far the loop is."""
    end = items[-1][1]
    captions(d, 24, y, items)
    for i, (t0, *_) in enumerate(items):
        c = d.animate(fill=[(0, AMBER), (end - .3, AMBER), (end, AMBER)] if i == 0 else
                      [(0, LINE), (t0, LINE), (t0 + .3, AMBER), (end - .3, AMBER), (end, LINE)])
        d.add('<rect x="%d" y="%d" width="16" height="5" rx="2.5" class="%s"/>' % (d.w - 24 - (len(items) - i) * 21 + 5, y - 11, c))


def screen(d, id, x, y, w=800, h=480, scale=1.0, r=8):
    """Opens a screen; close it with shut()."""
    d.defs.append('<clipPath id="%s"><rect width="%d" height="%d" rx="%s"/></clipPath>' % (id, w, h, num(r / scale)))
    d.add('<g transform="translate(%s,%s) scale(%s)"><g clip-path="url(#%s)">%s' % (
        num(x), num(y), num(scale), id, rect(-9, -9, w + 18, h + 18, BG, 0)))


def seam(d):
    """What is on the screen goes dark where the loop begins again."""
    d.add('<g class="%s">' % d.animate(opacity=[(0, 0), (.3, 1), (d.loop - .3, 1), (d.loop, 0)]))


def tabs(w, active, name, wide, mode=None, note=False, upright=False):
    """The row of tabs. mode is its colour while another player is steered."""
    hi = 104 if upright else 52
    out = [rect(-9, -9, w + 18, hi + 9, mode or BG, 0)]
    for i, (x, s) in enumerate(((53, 'Playing'), (161, 'Search'), (271, 'Sources'))):
        out.append(text(x, 34, s, 20, AMBER if i == active else INK, 700, 'middle'))
    x0, tw = ((0, 106), (112, 98), (223, 97))[active]
    out.append(rect(x0, 49, tw, 3, AMBER, 0))
    c = (326 + w) / 2 if upright else 326 + wide / 2
    out.append(rect(c - wide / 2, 0, wide, 52, AMBER if mode else RAISED))
    out.append(icon('note' if note else 'computer', c - wide / 2 + 27, 26, 28))
    out.append(text(c - wide / 2 + 48, 33, name, 20, ONAMBER if mode else INK))
    out.append(rect(0, hi, w, 1, SEP, 0))
    return ''.join(out)


def volume(d, x0, x1, y, track):
    """The volume slider; track is (second, 0..1)."""
    d.add(icon('volume', x0 - 38, y, 28) + rect(x0, y - 6, x1 - x0, 12, RAISED))
    cls = d.animate(transform=[(t, 'scale(%.3f,1)' % v) for t, v in track])
    d.add('<g transform="translate(%s,%s)"><rect y="-6" width="%s" height="12" rx="6" fill="%s" class="%s"/></g>' % (
        num(x0), num(y), num(x1 - x0), INK, cls))


def button(x, y, w, h, name, size, on=False):
    return rect(x, y, w, h, AMBER if on else RAISED, 8) + icon(name, x + w / 2, y + h / 2, size)


def bar(d, x, y, w, track):
    """The position bar; track is (second, 0..1)."""
    d.add(rect(x, y - 6, w, 12, RAISED))
    d.add('<g transform="translate(%s,%s)"><rect y="-6" width="%s" height="12" rx="3" fill="%s" class="%s"/><circle r="18" fill="%s" class="%s"/></g>' % (
        num(x), num(y), num(w), AMBER, d.animate(transform=[(t, 'scale(%.4f,1)' % v) for t, v in track]),
        AMBER, d.animate(transform=[(t, at(v * w, 0)) for t, v in track])))


def clock(d, x, y, size, pos, length, spans):
    """The time played, one text per second shown. pos(t) is the song's
    second at t, spans the parts of the loop it is shown in."""
    shown, dt = {}, .05
    for t0, t1 in spans:
        t, last = t0, None
        for k in range(round((t1 - t0) / dt)):
            t = t0 + k * dt
            s = int(pos(t) + 1e-6)
            if s != last:
                shown.setdefault(s, []).append([t, t1])
                if last is not None:
                    shown[last][-1][1] = t
                last = s
    for s, sp in shown.items():
        d.add(text(x, y, '%d:%02d / %d:%02d' % (*divmod(s, 60), *divmod(length, 60)), size, INK, 400, 'middle',
                   during(d, *map(tuple, sp)) + ' m'))


# ---------------------------------------------------------------- Playing

def playing():
    TAP, PREV, HOLD, FAST, OFF, NEXT, VOL, LOOP = 2, 7, 11.4, 12.4, 15.4, 19, 23, 27
    d = board('playing', LOOP, 3, 'The Playing tab: a tap on the position bar jumps, previous goes back to the '
              'start of the song, next held down spins it faster, a tap on next plays the next song, and the '
              'slider at the top sets the volume.')
    A, B = 209, 192                          # the songs' lengths

    # The song's spot. Held, next plays 2x, and up to 10x as the finger moves
    # to the edge, in even steps of pitch (internal/ui/spin.go).
    def speed(t):
        if not HOLD <= t < OFF:
            return 1
        return 2 * 5 ** max(0, min(1, (t - FAST) / 1.6))
    spots, p = [], 40.0
    for k in range(int(LOOP * 100) + 1):
        t = k / 100
        p = {TAP * 100: 120.0, PREV * 100: 0.0, NEXT * 100: 0.0}.get(k, p)
        spots.append(p)
        p += speed(t) / 100

    def pos(t):
        return spots[min(int(round(t * 100)), len(spots) - 1)]

    screen(d, 'playing', 16, 16)
    seam(d)
    d.add(tabs(800, 0, 'Kitchen', 130))
    volume(d, 541, 770, 26, [(0, .8), (VOL, .8), (VOL + .9, .35), (VOL + 1.3, .35), (VOL + 2.2, .8)])
    one, two = during(d, (0, NEXT)), during(d, (NEXT, LOOP))
    for cls, artist, title in ((one, 'Paloma Reyes', 'Desert Radio'), (two, 'Marla Venn', 'Paper Boats')):
        group(d, cls, text(400, 112, artist, 26, APPDIM, 400, 'middle'), text(400, 182, title, 36, INK, 700, 'middle'))
    clock(d, 400, 244, 30, pos, A, [(0, NEXT)])
    clock(d, 400, 244, 30, pos, B, [(NEXT, LOOP)])
    d.add(button(44, 281, 200, 110, 'prev', 64) + button(260, 281, 280, 110, 'pause', 72, True)
          + button(556, 281, 200, 110, 'next', 64))
    # A press shows on the button.
    for x, t0, t1 in ((44, PREV, PREV + .3), (556, HOLD, OFF), (556, NEXT, NEXT + .3)):
        group(d, during(d, (t0, t1)), rect(x, 281, 200, 110, '#fff', 8, ' fill-opacity=".2"'))
    ts = [0, TAP, TAP + .12, PREV, PREV + .12, HOLD] + [HOLD + .4 * i for i in range(1, 10)] + [OFF, NEXT, NEXT + .12, LOOP]
    track = [(t, pos(t - .02 if t in (TAP, PREV, NEXT) else t) / (A if t <= NEXT else B)) for t in ts]
    bar(d, 18, 448, 764, track)
    d.add('</g></g>')

    touch(d, [(TAP, 18 + 764 * 120 / A, 448)])
    touch(d, [(PREV, 144, 336)])
    path = [(HOLD, 656, 350), (FAST, 656, 350), (FAST + 1.6, 778, 350), (OFF, 778, 350)]
    touch(d, path)
    # How fast it spins, over the finger. The interface does not show it.
    group(d, during(d, (HOLD + .3, OFF)), '<g class="%s">' % d.animate(transform=glide([(t, min(x, 746), 262) for t, x, _ in path])),
          rect(-38, -22, 76, 40, INK, 20), '</g>')
    marks = [(HOLD + .3, FAST + .3, '2\u00d7'), (FAST + .3, FAST + .8, '3\u00d7'), (FAST + .8, FAST + 1.2, '5\u00d7'),
             (FAST + 1.2, FAST + 1.55, '7\u00d7'), (FAST + 1.55, OFF, '10\u00d7')]
    move = d.animate(transform=glide([(t, min(x, 746), 262) for t, x, _ in path]))
    d.add('<g class="%s">%s</g>' % (move, ''.join(
        text(0, 7, s, 22, BG, 700, 'middle', during(d, (t0, t1))) for t0, t1, s in marks)))
    touch(d, [(NEXT, 656, 336)])
    touch(d, [(VOL, 541 + 229 * .8, 26), (VOL + .9, 541 + 229 * .35, 26), (VOL + 1.3, 541 + 229 * .35, 26), (VOL + 2.2, 541 + 229 * .8, 26)])
    d.add('</g>')
    steps(d, 540, [
        (0, 5, 'Tap the bar', 'The song jumps there.'),
        (5, 10, 'Previous', 'Back to the start. In the first 3 seconds: the song before.'),
        (10, 17, 'Hold next', 'The song spins like a record: 2\u00d7, up to 10\u00d7 as you move right. Let go to play on.'),
        (17, 21.5, 'Tap next', 'The next song.'),
        (21.5, LOOP, 'Volume', 'Always there, on every tab.')])
    return d


# ----------------------------------------------------------------- Search

def search():
    OPEN, UP, UPEND, END, ENDEND = 1.6, 4.6, 6.4, 8.8, 10.6
    NOW, BACK, GRIP, GRIPEND, OUT, OUTEND, FIND, LOOP = 13, 17, 21, 22.6, 25, 26.2, 28.6, 34
    d = board('search', LOOP, 6, 'The Search tab: folders open with a tap, songs dragged onto the play queue come '
              'next or at the end, a double tap plays a song at once, and queued songs are moved by their grip or '
              'swiped away.')
    HL = 'Marla Venn \u00b7 Harbour Lights'
    song = {'moth': ('Moth', 'The Lamplighters \u00b7 Small Hours'), 'tram': ('Last Tram', 'Ostinato Club \u00b7 Night Shift'),
            'blue': ('Blue Hour', 'Sofia Brandt Trio \u00b7 Live at the Corner'),
            'low': ('Low Tide', HL), 'boats': ('Paper Boats', HL), 'lantern': ('Lantern Song', HL)}
    # The Walze from a second on: songs, row that plays, row interrupted.
    walze = [(0, ['moth', 'tram', 'blue'], 1, None),
             (UPEND, ['moth', 'tram', 'low', 'blue'], 1, None),
             (ENDEND, ['moth', 'tram', 'low', 'blue', 'boats'], 1, None),
             (NOW + .15, ['moth', 'lantern', 'tram', 'low', 'blue', 'boats'], 1, 2),
             (BACK, ['moth', 'lantern', 'tram', 'low', 'blue', 'boats'], 2, None),
             (GRIPEND, ['moth', 'lantern', 'tram', 'blue', 'low', 'boats'], 2, None),
             (OUTEND, ['moth', 'lantern', 'tram', 'blue', 'boats'], 2, None)]
    look = {'played': (BG, APPDIM, APPDIM), 'cur': (AMBER, ONAMBER, ONAMBER), 'int': (BROWN, INK, INK), 'next': (SURF, INK, APPDIM)}

    def row(x, y, w, pic, title, sub, bg=SURF, ink=INK, dim=APPDIM, clip=None):
        t = 40 if pic else 14
        out = rect(x, y, w, 60, bg) + (icon(pic, x + 20, y + 30, 24, ink) if pic else '')
        if sub:
            return out + text(x + t, y + 27, title, 19, ink) + text(x + t, y + 49, sub, 15, dim)
        return out + text(x + t, y + 37, title, 20, ink)

    screen(d, 'search', 16, 16)
    seam(d)
    d.add(tabs(800, 1, 'Kitchen', 130))
    volume(d, 541, 770, 26, [(0, .8)])

    # --- the library: a folder of folders, its songs, what the search found
    folders, songs, hits = during(d, (0, OPEN + .1), fade=.25), during(d, (OPEN + .1, FIND + .9), fade=.25), during(d, (FIND + .9, LOOP), fade=.15)
    d.defs.append('<clipPath id="lib"><rect y="53" width="477" height="427"/></clipPath>')
    d.add('<g clip-path="url(#lib)">')
    group(d, folders, *[row(0, 173 + 66 * i, 212, 'folder', s, None, AMBER if i == 1 else SURF, ONAMBER if i == 1 else INK)
                        for i, s in enumerate(('Juno Akers', 'Marla Venn', 'Ostinato Club', 'Paloma Reyes', 'Sofia Brandt'))],
          row(218, 173, 252, 'folder', 'Harbour Lights', None), text(195, 147, 'Music / Marla Venn', 16, APPDIM))
    slide = d.animate(transform=glide([(OPEN + .1, 90, 0), (OPEN + .6, 0, 0)]))
    group(d, songs, row(0, 173, 212, 'folder', 'Harbour Lights', None, AMBER, ONAMBER), text(195, 147, 'Music / Marla Venn / Harbour Lights', 16, APPDIM),
          '<g class="%s">' % slide, *[row(218, 173 + 66 * i, 252, 'note', s, 'Marla Venn \u00b7 Harbour Lights')
                                      for i, s in enumerate(('Low Tide', 'Paper Boats', 'Lantern Song', 'Salt and Cedar', 'The Long Way Home'))], '</g>')
    group(d, during(d, (0, FIND + .9)), rect(0, 113, 183, 54, RAISED), icon('up', 27, 140, 28), text(49, 147, 'Parent folder', 20))
    group(d, hits, row(0, 111, 212, 'folder', 'Copper Sky', 'Music / Paloma Reyes'),
          *[row(218, 111 + 66 * i, 252, 'note', s, 'Paloma Reyes \u00b7 Copper Sky')
            for i, s in enumerate(('Desert Radio', 'Copper Sky', 'Slow Train West'))])
    d.add('</g>')

    # --- the search field
    d.add(rect(0, 54, 417, 53, SURF) + rect(422, 54, 54, 53, RAISED) + '<path d="M442,73l14,14m0,-14l-14,14" stroke="%s" stroke-width="2.6"/>' % INK)
    group(d, during(d, (FIND, LOOP)), rect(1, 55, 415, 51, 'none', 6, ' stroke="%s" stroke-width="1.5"' % AMBER))
    group(d, during(d, (0, FIND + .9)), text(12, 87, 'Search', 20, APPDIM))
    typed = [(FIND + .9 + .22 * i, 'copper'[:i + 1]) for i in range(6)]
    for i, (t, s) in enumerate(typed):
        d.add(text(12, 87, s, 20, INK, 400, 'start', during(d, (t, typed[i + 1][0] if i < 5 else LOOP))))

    # --- the Walze
    d.defs.append('<clipPath id="roll"><rect x="482" y="53" width="318" height="373"/></clipPath>')
    d.add('<g clip-path="url(#roll)">' + rect(482, 53, 318, 373, BG, 0))
    d.add('<g class="%s">%s%s</g>' % (            # what a swipe uncovers
        during(d, (OUT, OUTEND)), rect(482, 53 + 4 * 66, 318, 60, ONRED), icon('bin', 512, 53 + 4 * 66 + 30, 28)))
    for id, (title, sub) in song.items():
        kinds, move, see = [], [], []
        for t, ids, cur, held in walze:
            here = id in ids
            i = ids.index(id) if here else None
            k = None if not here else 'cur' if i == cur else 'int' if i == held else 'played' if i < cur else 'next'
            if here:
                y = 53 + 66 * i
                if not move:
                    move, see = [(t, 0, y)], [(0, 1)] if t == 0 else [(t - .01, 0), (t + .3, 1)]
                elif move[-1][2] != y:
                    move += [(t, *move[-1][1:]), (t + .5, 0, y)]
                kinds.append((t, k))
            elif move and see[-1][1]:
                see += [(t, 1), (t + .05, 0)]
        if id == 'low':                      # swiped to the right
            i = next(j for j, m in enumerate(move) if m[0] == GRIPEND + .5)
            y = move[i][2]
            move[i + 1:] = [(OUT + .1, 0, y), (OUTEND - .1, 330, y), (LOOP, 330, y)]

        def paint(col):
            pts = [(0, look[kinds[0][1]][col])]
            for (_, a), (t, b) in zip(kinds, kinds[1:]):
                if a != b:
                    pts += [(t, look[a][col]), (t + .35, look[b][col])]
            return d.animate(fill=pts)
        ink, dim = paint(1), paint(2)
        d.add('<g class="%s"><g class="%s"><rect x="482" width="318" height="60" rx="6" class="%s"/>' % (
            d.animate(opacity=see), d.animate(transform=glide(move)), paint(0)))
        d.add('<path d="M494,21h20v2.500h-20zM494,28.800h20v2.500h-20zM494,36.600h20v2.500h-20z" class="%s"/>' % ink)
        d.add(text(526, 27, title, 19, None, 600, cls=ink))
        held = [(t, walze[i + 1][0]) for i, (t, ids, _, h) in enumerate(walze) if h is not None and ids[h] == id]
        if held:
            d.add(text(526, 49, sub, 15, None, cls=dim + ' ' + during(d, (0, held[0][0]), (held[0][1], LOOP))))
            d.add(text(526, 49, 'Continues after the song above', 15, INK, cls=during(d, *held)))
        else:
            d.add(text(526, 49, sub, 15, None, cls=dim))
        d.add('</g></g>')
    # Where a song dragged over it would go.
    for t0, t1, upper in ((UP, UPEND, True), (END, ENDEND, False)):
        t0 += .55
        d.add('<g class="%s">%s%s%s%s</g>' % (
            during(d, (t0, t1)), rect(482, 53, 318, 185, AMBER, 0, ' fill-opacity="%s"' % ('.56' if upper else '.19')),
            rect(482, 241, 318, 185, AMBER, 0, ' fill-opacity="%s"' % ('.19' if upper else '.56')),
            text(641, 153, 'Play next', 22, INK, 700, 'middle'), text(641, 341, 'Add to end', 22, INK, 700, 'middle')))
    # Where a song moved by its grip would go.
    group(d, during(d, (GRIP + .5, GRIPEND)), rect(482, 53 + 3 * 66 - 5, 318, 4, AMBER, 0))
    d.add('</g>')
    d.add(rect(482, 427, 318, 53, RAISED) + rect(559, 446, 14, 14, INK, 0) + text(586, 461, 'Stop at the end', 20))

    # --- the keyboard comes up from below
    keys = during(d, (FIND + .3, LOOP))
    parts = [rect(-9, 214, 500, 280, BG, 0), rect(480, 214, 330, 280, BG, 0), rect(482, 214, 318, 52, RAISED),
             rect(559, 233, 14, 14, INK, 0), text(586, 248, 'Stop at the end', 20)]
    for r, (x0, line) in enumerate(((5, 'qwertzuiop\u00fc'), (5, 'asdfghjkl\u00f6\u00e4'), (120, 'yxcvbnm'))):
        for i, c in enumerate(line):
            parts += [rect(x0 + 71.8 * i, 281 + 50 * r, 66, 43, RAISED), text(x0 + 71.8 * i + 33, 309 + 50 * r, c, 20, INK, 400, 'middle')]
    parts += [rect(5, 381, 110, 43, RAISED), rect(623, 381, 172, 43, RAISED), rect(5, 431, 108, 43, RAISED), text(59, 459, '123', 20, INK, 400, 'middle'),
              icon('up', 60, 402, 28), '<g transform="rotate(-90 709 402)">%s</g>' % icon('up', 709, 402, 28), rect(118, 431, 512, 43, RAISED), rect(649, 431, 146, 43, AMBER), text(722, 459, 'Done', 20, ONAMBER, 400, 'middle')]
    group(d, keys, *parts)
    d.add('</g></g>')

    def ghost(title, w, path):
        """The song's title on its way, above the finger."""
        d.add('<g class="%s"><g class="%s">%s%s</g></g>' % (
            during(d, (path[0][0] + .15, path[-1][0])), d.animate(transform=glide([(t, x, y - 46) for t, x, y in path])),
            rect(-w / 2, -21, w, 42, AMBER), text(0, 7, title, 20, ONAMBER, 700, 'middle')))

    touch(d, [(OPEN, 340, 203)])
    for title, w, path in (('Low Tide', 112, [(UP, 350, 203), (UP + 1.1, 640, 180), (UPEND, 640, 180)]),
                           ('Paper Boats', 142, [(END, 350, 269), (END + 1.1, 640, 390), (ENDEND, 640, 390)]),
                           ('Blue Hour', 124, [(GRIP, 504, 53 + 4 * 66 + 30), (GRIP + 1.1, 508, 252), (GRIPEND, 508, 252)])):
        ghost(title, w, path)
        touch(d, path)
    touch(d, [(NOW, 350, 335), (NOW + .2, 350, 335)], [NOW, NOW + .2])
    touch(d, [(OUT, 560, 347), (OUTEND, 780, 347)])
    touch(d, [(FIND, 200, 80)])
    d.add('</g>')
    steps(d, 540, [
        (0, 3.8, 'Tap a folder', 'Its content opens on the right.'),
        (3.8, 7.8, 'Drag to the upper half', 'The song plays next. Whole folders work too.'),
        (7.8, 12, 'Drag to the lower half', 'The song goes to the end.'),
        (12, 16, 'Double tap', 'It plays at once. The song it interrupts waits below.'),
        (16, 20, 'When it ends', 'The interrupted song goes on where it stopped.'),
        (20, 24, 'Drag the grip', 'The song moves to another place.'),
        (24, 27.6, 'Swipe right', 'The song leaves the Walze.'),
        (27.6, LOOP, 'Search', 'Artist, title, album or file name. Hits appear at once.')])
    return d


# ---------------------------------------------------------------- Sources

def sources():
    TAP, STEP = 2.2, 3.6
    LOOP = 3 + 4 * STEP
    d = board('sources', LOOP, 4, 'Adding a source: a folder on this device, a Windows share, an internet radio '
              'station or another player by its address.')
    screen(d, 'sources', 16, 16)
    seam(d)
    d.add(tabs(800, 2, 'Kitchen', 130))
    volume(d, 541, 770, 26, [(0, .8)])
    d.add(rect(4, 60, 184, 54, AMBER) + '<path d="M20,87h18m-9,-9v18" stroke="%s" stroke-width="2.6"/>' % INK + text(48, 94, 'Add Source\u2026', 20, ONAMBER))
    for y, h, name, sub, buttons in ((132, 112, 'This player: Kitchen', 'Other players see this name. 2 other players online.', ['Rename']),
                                     (264, 124, 'smb://nas/Music', '29 songs', ['Rescan', 'Remove']), (408, 120, 'Phone', '', ['Sync'])):
        d.add(rect(4, y, 786, h, SURF, 8) + text(22, y + 39, name, 20, INK, 700) + text(22, y + 90, sub, 15, APPDIM))
        for i, b in enumerate(buttons):
            d.add(rect(652, y + 6 + 60 * i, 132, 53, RAISED) + text(718, y + 39 + 60 * i, b, 20, INK, 400, 'middle'))
    d.add('<g class="%s">' % during(d, (TAP + .15, LOOP), fade=.15))
    d.add(rect(-9, -9, 818, 498, BG, 0) + text(190, 47, 'Add Source', 28, INK, 700))
    for i, (pic, s) in enumerate((('folder', 'Folder on this device'), ('computer', 'Windows share'), ('note', 'Internet radio'), ('computer', 'Player by address'))):
        t, wide = 3 + STEP * i, 10.2 * len(s)
        d.add('<rect x="190" y="%d" width="420" height="53" rx="6" class="%s"/>' % (
            116 + 60 * i, d.animate(fill=[(t, RAISED), (t + .25, AMBER), (t + STEP, AMBER), (t + STEP + .25, RAISED)] if i < 3 else [(t, RAISED), (t + .25, AMBER)])))
        ink = d.animate(fill=[(t, INK), (t + .25, ONAMBER), (t + STEP, ONAMBER), (t + STEP + .25, INK)] if i < 3 else [(t, INK), (t + .25, ONAMBER)])
        d.add(icon(pic, 400 - wide / 2, 142 + 60 * i, 28) + text(422 - wide / 2, 149 + 60 * i, s, 20, None, cls=ink))
    d.add(rect(190, 410, 420, 53, RAISED) + text(400, 443, 'Cancel', 20, INK, 400, 'middle') + '</g>')
    d.add('</g></g>')
    touch(d, [(TAP, 96, 87)])
    d.add('</g>')
    steps(d, 540, [(t0, t1, a, b) for (t0, t1), (a, b) in zip(
        [(0, 3)] + [(3 + STEP * i, 3 + STEP * (i + 1)) for i in range(4)],
        [('Add Source\u2026', 'Every source is read at once, and again at each start.'),
         ('Folder on this device', 'With all its subfolders.'),
         ('Windows share', 'User name and password stay on this player.'),
         ('Internet radio', 'The address of a stream or a playlist. "Test" tries it.'),
         ('Player by address', 'Only if the players do not find each other.')])])
    return d


# --------------------------------------------------- steering another player

def steer():
    OPEN, PICK, PLAY, VOL, LOOP = 2.4, 5.6, 9, 13, 18
    d = board('steer', LOOP, 11, 'A phone steers the player Kitchen: a tap on the player\'s name, choose Kitchen, '
              'press play, and the music comes from the kitchen.', h=580)
    LENGTH = 176
    vol = [(0, .8), (VOL, .8), (VOL + 1, .4), (LOOP, .4)]
    edge = 'stroke="#454c55" stroke-width="2"'

    def pos(t):
        return 72 + max(0, t - PLAY)
    track = [(0, 72 / LENGTH), (PLAY, 72 / LENGTH), (LOOP, pos(LOOP) / LENGTH)]

    def face(w, h, ys, name, wide, mode, side, upright, empty=False):
        """A Playing tab; ys: the baselines, the buttons and the bar."""
        d.add(tabs(w, 0, name, wide, mode, upright=upright))
        volume(d, 84 if upright else 541, w - 30, 78 if upright else 26, vol if not empty else [(0, .6)])
        artist, title, time, by, py = ys
        d.add(text(w / 2, artist, 'Nothing playing' if empty else 'Sofia Brandt Trio', 26, APPDIM, 400, 'middle')
              + text(w / 2, title, 'MultiPlayer' if empty else 'Blue Hour', 36, INK, 700, 'middle'))
        x = (w - 3.4 * side - 32) / 2
        d.add(button(x, by, side, 110, 'prev', 64) + rect(x + side + 16, by, side * 1.4, 110, AMBER, 8)
              + button(x + 2.4 * side + 32, by, side, 110, 'next', 64))
        c = x + side + 16 + side * .7
        if empty:
            d.add(icon('play', c, by + 55, 72) + rect(18, py - 6, w - 36, 12, RAISED))
        else:
            group(d, during(d, (0, PLAY)), icon('play', c, by + 55, 72))
            group(d, during(d, (PLAY, LOOP)), icon('pause', c, by + 55, 72))
            clock(d, w / 2, time, 30, pos, LENGTH, [(0, LOOP)])
            bar(d, 18, py, w - 36, track)

    # The phone, 600 across at the app's zoom of 0.6 for phones.
    P, px, py = .47, 40, 42
    d.add(rect(px - 8, py - 22, 600 * P + 16, 880 * P + 38, '#0b0c0d', 26, ' ' + edge) + rect(px + 300 * P - 26, py - 13, 52, 5, LINE, 2.5))
    screen(d, 'phone', px, py, 600, 880, P, 6)
    seam(d)
    up = (250, 335, 425, 530, 848)
    face(600, 880, up, 'Phone', 122, None, 165, True, True)
    d.add('<g class="%s">' % during(d, (PICK + .15, LOOP)))
    d.add(rect(-9, -9, 618, 900, BG, 0))
    face(600, 880, up, 'Kitchen', 136, BROWN, 165, True)
    d.add('</g><g class="%s">' % during(d, (OPEN + .15, PICK + .15)))
    d.add(rect(-9, -9, 618, 900, BG, 0) + text(40, 330, 'Play on', 28, INK, 700))
    for i, s in enumerate(('Phone (this one)', 'Kitchen', 'Laptop')):
        wide = 10.4 * len(s)
        d.add(rect(40, 350 + 62 * i, 520, 54, RAISED if i else AMBER) + icon('computer', 300 - wide / 2, 377 + 62 * i, 28)
              + text(322 - wide / 2, 384 + 62 * i, s, 20, INK if i else ONAMBER))
    d.add(rect(40, 600, 520, 54, RAISED) + text(300, 634, 'Cancel', 20, INK, 400, 'middle'))
    d.add('</g></g></g></g>')
    d.add(text(px + 300 * P, 500, 'Phone', 17, DIM, 600, 'middle'))

    # Kitchen's panel on its stand.
    K, kx, ky = .49, 411, 110
    d.add('<path d="M510,%d h196l20,22h-236z" fill="#3a4048"/>' % (ky + 480 * K + 13) + rect(kx - 13, ky - 13, 800 * K + 26, 480 * K + 26, '#0b0c0d', 14, ' ' + edge))
    screen(d, 'kitchen', kx, ky, 800, 480, K, 4)
    seam(d)
    face(800, 480, (112, 182, 244, 281, 448), 'Kitchen', 130, None, 200, False)
    d.add('</g></g></g>')
    d.add(text(608, 406, 'Kitchen', 17, DIM, 600, 'middle'))
    # It sounds in the kitchen, softer with the volume down.
    d.add('<g class="%s">' % d.animate(opacity=[(PLAY, 0), (PLAY + .1, 1), (VOL, 1), (VOL + 1, .45), (LOOP - .3, .45), (LOOP, 0)]))
    for i, r in enumerate((14, 26, 38)):
        pts, t = [(PLAY, .1)], PLAY + .2 + i * .2
        while t < LOOP - 1.6:
            pts += [(t, .1), (t + .16, .9), (t + 1.1, .1)]
            t += 1.6
        d.add('<g transform="translate(390,228) scale(-1,1)"><path d="M%s,%sA%d,%d 0 0 1 %s,%s" fill="none" stroke="%s" stroke-width="3" stroke-linecap="round" class="%s"/></g>' % (
            num(r * .72), num(-r * .69), r, r, num(r * .72), num(r * .69), AMBER, d.animate(opacity=pts)))
    d.add('</g>')

    on = lambda x, y: (px + x * P, py + y * P)
    touch(d, [(OPEN, *on(463, 26))])
    touch(d, [(PICK, *on(300, 439))])
    touch(d, [(PLAY, *on(300, 585))])
    x0, x1 = 84, 570
    touch(d, [(VOL, *on(x0 + (x1 - x0) * .8, 78)), (VOL + 1, *on(x0 + (x1 - x0) * .4, 78))])
    steps(d, 538, [
        (0, 4, 'Tap the player\u2019s name', 'It stands next to the tabs as soon as another player is there.'),
        (4, 7.4, 'Choose where to play', 'The list shows every player at home.'),
        (7.4, 12, 'Press play', 'The music comes from Kitchen. The brown row says: you steer another player.'),
        (12, LOOP, 'Volume, search, Walze', 'Everything acts there now.')])
    return d


# ---------------------------------------------------------------- latency

def latency():
    LATE, SET, DONE, LOOP = .2, 6.6, 8.2, 16
    d = board('latency', LOOP, 3.6, 'Test sound clicks once a second on three players. The Bluetooth speaker clicks '
              '200 ms late until its latency is set to 200 ms; then all three click together.', h=500)
    X0, X1 = 330, 796                        # one second and a half, twice over
    names = (('Kitchen', None), ('Laptop', None), ('Phone', 'Bluetooth speaker'))
    PX = (X1 - X0) / 2                       # pixels per second; the sweep is 2 s

    def late(t, i):
        """How late the player's click is heard. The change acts from the
        click after it on."""
        return LATE * max(0, min(1, (DONE - t) / (DONE - SET - .3))) if i == 2 and t > SET + .3 else LATE if i == 2 else 0
    for i, (name, sub) in enumerate(names):
        y = 62 + 84 * i
        d.add(text(30, y + (6 if not sub else -2), name, 21, INK, 700) + (text(30, y + 22, sub, 16, DIM) if sub else ''))
        d.add(rect(X0, y - 30, X1 - X0, 60, BG, 8))
        flash, ring = [], []
        for s in range(LOOP):
            t = s + .5 + late(s + .5, i)
            flash += [(t - .01, .18), (t, 1), (t + .3, .18)]
            ring += [(t - .01, 0), (t, .9), (t + .35, 0)]
        d.add(icon('volume', 270, y, 38, FAINT) + '<g class="%s">%s</g>' % (d.animate(opacity=flash), icon('volume', 270, y, 38, AMBER)))
        for k in range(2):                   # the two clicks of a sweep
            x = X0 + PX * (k + .5)
            pts = [(0, at(LATE * PX, 0)), (SET + .3, at(LATE * PX, 0)), (DONE, at(0, 0))] if i == 2 else None
            see = []
            for s in range(k, LOOP, 2):
                t = s + .5 + late(s + .5, i)
                see += [(t - .01, .25), (t, 1), (t + .5, .25)]
            d.add('<g transform="translate(%s,%s)"><g class="%s"><rect x="-3" y="-22" width="6" height="44" rx="3" fill="%s" class="%s"/></g></g>' % (
                num(x), num(y), d.animate(transform=pts) if pts else '', AMBER, d.animate(opacity=see)))
    for k in range(2):
        x = X0 + PX * (k + .5)
        d.add('<path d="M%s,28V264" stroke="%s" stroke-dasharray="3 6"/>' % (num(x), FAINT))
    sweep = []
    for s in range(0, LOOP, 2):
        sweep += [(s, at(0, 0)), (s + 1.999, at(X1 - X0, 0))]
    d.add('<path d="M%d,28V264" stroke="#fff" stroke-opacity=".5" stroke-width="2" class="%s"/>' % (X0, d.animate(transform=sweep)))
    group(d, during(d, (0, SET + .3), fade=.3), text(X0 + PX * .5 + LATE * PX + 12, 62 + 168 + 6, '200 ms late', 16, AMBER2))

    # The phone's card on the page of the virtual player.
    y = 336
    d.add(rect(20, 290, 792, 106, BG, 10) + text(40, 322, 'Phone', 19, INK, 700) + text(40, y + 24, 'Latency', 20, APPDIM))
    d.add(rect(130, y - 9, 47, 52, RAISED) + text(153, y + 24, '\u22125', 20, INK, 400, 'middle')
          + rect(659, y - 9, 47, 52, RAISED) + text(682, y + 24, '+5', 20, INK, 400, 'middle'))
    x = lambda ms: 201 + 434 * (ms + 200) / 1200
    d.add(rect(201, y + 11, 434, 12, RAISED))
    lock = [(SET - .3, '#80868f'), (SET - .1, AMBER), (DONE + 5, AMBER), (DONE + 5.2, '#80868f')]
    d.add('<g class="%s"><circle cy="%d" r="18" class="%s"/></g>' % (
        d.animate(transform=glide([(SET + .3, x(0), 0), (DONE, x(200), 0), (LOOP - .2, x(200), 0), (LOOP, x(0), 0)])), y + 17, d.animate(fill=lock)))
    n = 8
    for k in range(n + 1):
        t = SET + .3 + (DONE - SET - .3) * k / n
        d.add(text(796, y + 24, '%d ms' % (200 * k // n), 20, APPDIM, 400, 'end',
                   during(d, *([(0, t + .1), (LOOP - .1, LOOP)] if k == 0 else [(t, LOOP - .1)] if k == n else [(t + .1 * (k == 0), SET + .3 + (DONE - SET - .3) * (k + 1) / n)]))))
    touch(d, [(SET, x(0), y + 17), (SET + .3, x(0), y + 17), (DONE, x(200), y + 17)])
    steps(d, 450, [
        (0, 5.6, 'Test sound', 'Every player clicks once a second. The Bluetooth speaker is late.'),
        (5.6, 9, 'Tap the slider, then drag', 'The player starts that much earlier.'),
        (9, LOOP, 'In sync', 'Done when all clicks fall together.')])
    return d


# ------------------------------------------------------------------ mouse

def mouse():
    LOOP = 3
    d = board('mouse', LOOP, .6, 'The mouse on the Pi: left button play and pause, right button next song, wheel volume.', h=190)
    for i, (what, part) in enumerate((('play / pause', 'L'), ('next song', 'R'), ('volume', 'W'))):
        x, on = 40 + 264 * i, d.animate(opacity=[(i, 0), (i + .12, 1), (i + .8, 1), (min(i + 1, LOOP), 0)])
        body = 'M0,52V40a40,40 0 0 1 80,0v50a40,40 0 0 1 -80,0z'
        d.add('<g transform="translate(%d,28)"><path d="%s" fill="%s" stroke="#454c55" stroke-width="2"/>' % (x, body, RAISED))
        lit = {'L': '<path d="M0,56V40a40,40 0 0 1 38,-40v56z" fill="%s"/>', 'R': '<path d="M80,56V40a40,40 0 0 0 -38,-40v56z" fill="%s"/>',
               'W': '<rect x="33" y="14" width="14" height="30" rx="7" fill="%s"/>'}[part] % AMBER
        d.add('<g class="%s">%s</g>' % (on, lit))
        d.add('<path d="M0,56h80M40,0v14M40,44v12" stroke="#454c55" stroke-width="2"/><rect x="33" y="14" width="14" height="30" rx="7" fill="none" stroke="#868d96" stroke-width="2"/></g>')
        for j, pic in enumerate((('play', 'pause'), ('next',), ('volume',))[i]):
            d.add(icon(pic, x + 122 + 34 * j, 78, 38))
        d.add(text(x + 104, 128, what, 20, DIM))
    return d


DRAWINGS = [playing, search, sources, steer, latency, mouse]
