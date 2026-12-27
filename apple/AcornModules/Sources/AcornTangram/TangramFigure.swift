import Foundation

/// What a bot does, as far as its avatar shows it.
public enum TangramState: String, CaseIterable, Sendable, Hashable {
    case idle, thinking, reading, writing, computer, waiting, done, error, asleep, listening, speaking

    /// The bot rests: one still picture is enough.
    public var isCalm: Bool {
        switch self {
        case .idle, .done, .error, .asleep: return true
        default: return false
        }
    }

    /// The motion repeats (`TangramFigure.loop`), so it can be
    /// drawn once and played again.
    var isFilm: Bool {
        switch self {
        case .thinking, .reading, .writing, .computer, .waiting: return true
        default: return false
        }
    }

    /// The bot has something to do.
    var isWork: Bool { isFilm && self != .waiting }

    /// nil: the bot keeps its own shape.
    var pose: Figure? {
        switch self {
        case .thinking: return Pose.orbit
        case .reading: return Pose.book
        case .writing: return Pose.pencil
        case .computer: return Pose.laptop
        case .waiting: return Pose.alert
        case .done: return Pose.square
        case .error: return Pose.heap
        case .idle, .asleep, .listening, .speaking: return nil
        }
    }
}

/// Everything that makes one bot look like itself.
public struct TangramLook: Hashable, Sendable {
    public var shape: TangramShape
    /// Three colors from the bot; seven shades come from them.
    public var colors: [TangramColor]
    /// Shifts blinks and small motions, so two bots do not move in step.
    public var seed: Int
    /// The user's own shape or picture. It goes before `shape`.
    public var own: TangramOwn?

    public init(shape: TangramShape, colors: [TangramColor], seed: Int, own: TangramOwn? = nil) {
        self.shape = shape
        self.colors = colors
        self.seed = seed
        self.own = own
    }

    /// The figure at rest.
    var rest: Figure { own?.shape?.figure ?? shape.figure }

    /// Without the picture: what the tiles need to know.
    var tiles: TangramLook { TangramLook(shape: shape, colors: colors, seed: seed, own: TangramOwn(shape: own?.shape, picture: nil)) }

    /// One shade for each tile.
    public var shades: [TangramColor] {
        var c = colors
        while c.count < 3 { c.append(TangramColor(0.6, 0.6, 0.6)) }
        let (a, b, d) = (c[0], c[1], c[2])
        return [a, b, d, b.mixed(.deep, 0.2), d.mixed(.white, 0.35), a.mixed(d, 0.5), a.mixed(b, 0.5)]
    }
}

/// The look of an eye in numbers, so that every look melts into the next.
struct EyeLook: Sendable {
    var open = 1.0
    /// Upper lid, its slope (inner end down), lower lid.
    var upper = 1.05, slope = 0.0, lower = -1.05
    /// How a closed eye bends: up is happy, down is asleep.
    var bend = -0.2
    var size = 1.0
    /// Crossed out.
    var cross = 0.0
    /// Looks up or down.
    var gaze = 0.0

    static func of(_ state: TangramState) -> EyeLook {
        var e = EyeLook()
        switch state {
        case .idle, .thinking: break
        case .reading: e.upper = 0.42; e.gaze = -0.22
        case .writing: e.upper = 0.34; e.slope = 0.3; e.gaze = -0.3; e.size = 0.98
        case .computer: e.size = 1.06; e.lower = -0.72
        case .waiting: e.size = 1.2; e.slope = -0.22; e.upper = 0.86
        case .done: e.open = 0; e.bend = 0.62; e.size = 1.12
        case .error: e.open = 0; e.cross = 1
        case .asleep: e.open = 0; e.bend = -0.42
        case .listening: e.size = 1.1
        case .speaking: e.size = 1.03
        }
        return e
    }

    mutating func ease(to g: EyeLook, _ m: Double) {
        open += (g.open - open) * m
        upper += (g.upper - upper) * m
        slope += (g.slope - slope) * m
        lower += (g.lower - lower) * m
        bend += (g.bend - bend) * m
        size += (g.size - size) * m
        cross += (g.cross - cross) * m
        gaze += (g.gaze - gaze) * m
    }
}

/// One bot at one moment: seven tiles on springs, two eyes, and the frame
/// around them. A value without a view, so films can be drawn off the main thread.
public struct TangramFigure: Sendable {
    /// The motion of a working bot repeats after this many seconds.
    static func loop(_ state: TangramState) -> Double { state == .thinking ? 9.6 : 4.8 }
    private static let turn = 2 * Double.pi
    /// All speeds of a working bot are a multiple of this one.
    private static let beat = 2 * Double.pi / 4.8

    /// A tile on its springs: where it lies, and how fast each of that changes.
    struct Piece: Sendable { var at = P(0, 0, 0), vx = 0.0, vy = 0.0, va = 0.0, vf = 0.0 }
    struct LiveEye: Sendable { var tile = -1, u = 0.0, v = 0.0, shown = 0.0 }

    public var look: TangramLook { didSet { if look.colors != oldValue.colors { shades = look.shades } } }
    /// Voice level, 0…1.
    public var level = 0.0
    /// Where the pointer is, -1…1. The eyes look there and the tiles tilt.
    public var pointer = SIMD2<Double>(0, 0)
    /// Off for a picture that must not have a face.
    public var showsEyes = true
    /// A tile the user holds, at this place.
    var held: (tile: Int, at: SIMD2<Double>)?
    /// Small motions at rest: 0 none, 1 all.
    var liveliness = 0.0

    private(set) var pieces = [Piece](repeating: Piece(), count: 7)
    private(set) var order: [Tile] = Tile.allCases
    private(set) var eyes = [LiveEye(), LiveEye()]
    private(set) var eyeLook = EyeLook()
    private(set) var eyeSize = 1.0
    private(set) var gaze = SIMD2<Double>(0, 0)
    private(set) var tilt = SIMD2<Double>(0, 0)
    private(set) var center = SIMD2<Double>(0, 0)
    private(set) var radius = 2.1
    private(set) var blink = 1.0
    /// The dot of the exclamation mark is amber in every color theme.
    private(set) var amber = 0.0
    private(set) var shades: [TangramColor]
    private var state: TangramState?
    private var since = 0.0
    private var restless = 0.0

    public init(look: TangramLook, state: TangramState = .idle, time: Double = 0, lively: Bool = false) {
        self.look = look
        shades = look.shades
        liveliness = lively ? 1 : 0
        snap(to: state, time: time)
    }

    /// Nothing moves any more, apart from what `liveliness` moves.
    var isSettled: Bool {
        guard since > 0.8, held == nil, abs(tilt.x) + abs(tilt.y) < 0.004 else { return false }
        return pieces.allSatisfy { abs($0.vx) + abs($0.vy) + abs($0.va) + abs($0.vf) < 0.02 }
    }

    private var seed: Double { Double(look.seed.magnitude % 97) }

    /// Jumps to the state without a motion.
    mutating func snap(to state: TangramState, time: Double) {
        self.state = state
        since = 10
        restless = liveliness
        let f = state.pose ?? look.rest
        for (i, p) in target(state, f, time).enumerated() { pieces[i] = Piece(at: p) }
        order = f.order
        center = f.center
        radius = f.radius
        eyeLook = .of(state)
        eyeSize = f.eyeSize
        amber = state == .waiting ? 1 : 0
        tilt = pointer
        for i in 0..<2 {
            guard i < f.eyes.count else { eyes[i] = LiveEye(); continue }
            eyes[i] = LiveEye(tile: f.eyes[i].tile.rawValue, u: f.eyes[i].x, v: f.eyes[i].y, shown: 1)
        }
        gaze = pointer + SIMD2(0, eyeLook.gaze)
        blink = 1
    }

    /// Where the tiles want to be.
    private func target(_ state: TangramState, _ f: Figure, _ t: Double) -> [P] {
        var p = f.pieces
        let base = look.rest, w = Self.beat
        func move(_ tile: Tile, _ x: Double, _ y: Double, _ turn: Double = 0) {
            p[tile.rawValue].x += x
            p[tile.rawValue].y += y
            p[tile.rawValue].angle += turn
        }
        func rotate(_ a: Double, around o: SIMD2<Double> = .zero, stretch: Double = 1) {
            let c = cos(a), s = sin(a)
            for i in p.indices {
                let x = p[i].x - o.x, y = p[i].y - o.y
                p[i].x = o.x + x * c - y * s
                p[i].y = o.y + (x * s + y * c) * stretch
                p[i].angle += a
            }
        }
        switch state {
        case .idle, .listening, .speaking:
            let k = restless
            if k > 0.001 {
                for m in base.life {
                    let s = sin(t * m.speed * 1.25 + seed) * k
                    move(m.tile, m.x * s, m.y * s, m.turn * s)
                }
                for i in p.indices { p[i].y += sin(t * 1.6) * 0.025 * k }
                if base.rock != 0 { rotate(base.rock * .pi / 180 * sin(t * 1.3) * k) }
            }
            if state == .speaking { for m in base.talk { move(m.tile, m.x * level * 1.5, m.y * level * 1.5, m.turn * level * 1.4) } }
            // Leans over to hear better.
            if state == .listening { rotate(-0.07 - 0.10 * level, around: f.center) }
        case .thinking:
            // The large tiles circle inside, the small ones outside the other
            // way. Each turns a quarter now and then.
            for (i, corners) in Tile.corners.enumerated() {
                let step = floor(t / 1.2 + Double(i) * 0.31)
                let b = (step * 90 + Double(i) * 45) * .pi / 180, c = cos(b), s = sin(b)
                let m = corners.reduce(SIMD2<Double>.zero, +) / Double(corners.count)
                let large = i < 2
                let a = large ? Double(i) * .pi + t * w / 2 : Double(i - 2) / 5 * Self.turn - t * w / 2
                let r = large ? 1.15 : 1.85
                p[i] = P(cos(a) * r - (m.x * c - m.y * s), sin(a) * r - (m.x * s + m.y * c), 0)
                p[i].angle = b
            }
        case .reading:
            // The right page lifts.
            let lift = max(0, sin(t * w * 2)) * 0.09, c = cos(lift), s = sin(lift)
            for i in 2..<7 {
                let x = p[i].x, y = p[i].y
                p[i].x = x * c - y * s
                p[i].y = x * s + y * c
                p[i].angle += lift
            }
        case .writing:
            let x = 0.2 * sin(t * w * 5), y = 0.09 * sin(t * w * 10)
            for tile in Tile.allCases where tile != .slant { move(tile, x, y) }
        case .computer:
            move(.d, 0, -0.09 * max(0, sin(t * w * 8)))
            move(.e, 0, -0.09 * max(0, sin(t * w * 8 + 2)))
            move(.slant, 0, -0.09 * max(0, sin(t * w * 7 + 4)))
            move(.square, 0.14 * sin(t * w), 0.18 * sin(t * w * 2))
        case .waiting:
            let hop = abs(sin(t * w * 2.5)) * 0.3
            for tile in Tile.allCases where tile != .square { move(tile, 0, hop) }
        case .asleep:
            rotate(-0.26, around: f.center, stretch: 1 + 0.022 * sin(t * 1.3) * restless)
            for i in p.indices { p[i].y -= 0.12 }
        case .done, .error: break
        }
        return p
    }

    /// Goes on by `dt` seconds. `time` is the clock that drives what repeats.
    public mutating func step(to state: TangramState, time t: Double, dt: Double) {
        if self.state != state { self.state = state; since = 0 }
        since += dt
        restless += (liveliness - restless) * ease(3, dt)
        if abs(liveliness - restless) < 0.002 { restless = liveliness }
        let f = state.pose ?? look.rest, goal = target(state, f, t)
        // The tiles change places while they fly, not before.
        if since > 0.13 { order = f.order }
        easeFrame(to: f, dt)
        moveTiles(to: goal, dt)
        easeFace(to: state, f, t, dt)
        moveEyes(to: f.eyes, dt)
    }

    private func ease(_ speed: Double, _ dt: Double) -> Double { min(1, dt * speed) }

    /// The frame widens while tiles fly, so none is cut off. It does not follow
    /// a tile that the user holds.
    private mutating func easeFrame(to f: Figure, _ dt: Double) {
        var far = 0.0
        if held == nil {
            for (p, corners) in zip(pieces, Tile.corners) {
                let place = p.at.place
                for q in corners { let v = place(q) - center; far = max(far, abs(v.x), abs(v.y)) }
            }
        }
        center += (f.center - center) * ease(7, dt)
        let want = held != nil ? radius : max(f.radius, min(f.radius * 1.6, far + 0.22))
        radius += (want - radius) * ease(want > radius ? 20 : 7, dt)
        if held == nil { radius = max(radius, min(f.radius * 2.2, far + 0.05)) }
    }

    private mutating func moveTiles(to goal: [P], _ dt: Double) {
        let n = max(1, Int((dt / 0.017).rounded(.up))), h = dt / Double(n)
        for i in 0..<7 {
            if let held, held.tile == i {
                pieces[i].at.x = held.at.x
                pieces[i].at.y = held.at.y
                pieces[i].vx = 0
                pieces[i].vy = 0
                continue
            }
            let stiff = 128 - Double(i) * 9, damp = 15.5, same = i == Tile.square.rawValue ? Self.turn / 4 : Self.turn
            var p = pieces[i]
            let g = goal[i]
            for _ in 0..<n {
                var da = g.angle - p.at.angle
                da -= (da / same).rounded() * same
                p.va += (da * stiff - p.va * damp) * h
                p.at.angle += p.va * h
                p.vx += ((g.x - p.at.x) * stiff - p.vx * damp) * h
                p.at.x += p.vx * h
                p.vy += ((g.y - p.at.y) * stiff - p.vy * damp) * h
                p.at.y += p.vy * h
                p.vf += ((g.flip - p.at.flip) * stiff - p.vf * damp) * h
                p.at.flip += p.vf * h
            }
            pieces[i] = p
        }
    }

    /// The look of the eyes, and where they look.
    private mutating func easeFace(to state: TangramState, _ f: Figure, _ t: Double, _ dt: Double) {
        let l = EyeLook.of(state)
        eyeLook.ease(to: l, ease(state == .waiting ? 14 : 10, dt))
        eyeSize += (f.eyeSize - eyeSize) * ease(7, dt)
        amber += ((state == .waiting ? 1 : 0) - amber) * ease(8, dt)
        blink = l.open > 0 && (state.isFilm || restless > 0.5) ? blinking(state, t) : 1
        var to = pointer + SIMD2(0, l.gaze)
        switch state {
        case .reading:
            // Along a line, then quickly back.
            let g = (t / 1.6).truncatingRemainder(dividingBy: 1)
            to.x += g < 0.86 ? -0.8 + 1.6 * g / 0.86 : 0.8 - 1.6 * (g - 0.86) / 0.14
        case .writing: to.x += -0.45 + 0.25 * sin(t * Self.beat * 5)
        case .computer:
            let s = sin(t * Self.beat)
            to.x += 0.7 * (s < 0 ? -1 : 1) * min(1, abs(s) * 3)
        case .idle where restless > 0.5 && pointer == .zero:
            let g = sin(t * 0.45 + seed)
            to.x += max(0, min(1, (abs(g) - 0.6) * 5)) * 0.6 * (g < 0 ? -1 : 1)
        default: break
        }
        to = to.clamped(lowerBound: SIMD2(repeating: -1), upperBound: SIMD2(repeating: 1))
        gaze += (to - gaze) * ease(12, dt)
        tilt += (pointer - tilt) * ease(8, dt)
    }

    private mutating func moveEyes(to goal: [Eye], _ dt: Double) {
        for i in 0..<2 {
            guard i < goal.count else { eyes[i].shown = max(0, eyes[i].shown - dt * 9); continue }
            let g = goal[i]
            if eyes[i].shown <= 0 || eyes[i].tile == g.tile.rawValue {
                if eyes[i].shown <= 0 { eyes[i] = LiveEye(tile: g.tile.rawValue, u: g.x, v: g.y, shown: 0) }
                eyes[i].u += (g.x - eyes[i].u) * ease(9, dt)
                eyes[i].v += (g.y - eyes[i].v) * ease(9, dt)
                eyes[i].shown = min(1, eyes[i].shown + dt * 6)
            } else {
                // Another tile has the eye now: close here, open there.
                eyes[i].shown = max(0, eyes[i].shown - dt * 9)
            }
        }
    }

    private func blinking(_ state: TangramState, _ t: Double) -> Double {
        func lid(_ u: Double) -> Double { u > 0 && u < 0.17 ? abs(u - 0.085) / 0.085 : 1 }
        if state.isFilm { return lid((t + seed * 0.37).truncatingRemainder(dividingBy: 4.8)) }
        let period = 3.6 + seed.truncatingRemainder(dividingBy: 3) * 0.7, u = t + seed * 1.7
        let phase = u.truncatingRemainder(dividingBy: period), twice = Int(u / period) % 4 == 1
        return lid(phase) * (twice ? lid(phase - 0.26) : 1)
    }

    /// Goes on without drawing, so that a figure is in the middle of its motion.
    mutating func warmUp(_ state: TangramState, until t: Double, seconds: Double = 1.2) {
        let n = Int(seconds * 60)
        for i in 1...n { step(to: state, time: t - seconds + seconds * Double(i) / Double(n), dt: seconds / Double(n)) }
    }

    // MARK: Touch

    /// The figure's coordinates of a point in the unit frame (0…1, y down).
    func place(_ q: SIMD2<Double>) -> SIMD2<Double> {
        SIMD2(center.x + (q.x * 2 - 1) * radius, center.y + (1 - q.y * 2) * radius)
    }

    /// The front tile at that place.
    func tile(at q: SIMD2<Double>) -> Int? {
        for t in order.reversed() {
            let own = pieces[t.rawValue].at.unplace(q), shape = Tile.corners[t.rawValue]
            var inside = false, j = shape.count - 1
            for i in shape.indices {
                let a = shape[i], b = shape[j]
                if (a.y > own.y) != (b.y > own.y), own.x < (b.x - a.x) * (own.y - a.y) / (b.y - a.y) + a.x { inside.toggle() }
                j = i
            }
            if inside { return t.rawValue }
        }
        return nil
    }

    /// The tiles jump apart and find back.
    mutating func hop() {
        for i in pieces.indices {
            let a = atan2(pieces[i].at.y - center.y, pieces[i].at.x - center.x)
            pieces[i].vx += cos(a) * 9
            pieces[i].vy += sin(a) * 9 + 5
            pieces[i].va += i.isMultiple(of: 2) ? -9 : 9
        }
        since = 0.2
    }
}
