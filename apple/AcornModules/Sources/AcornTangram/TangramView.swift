import QuartzCore
import SwiftUI

#if canImport(UIKit)
import UIKit
public typealias TangramPlatformView = UIView
typealias TangramRepresentable = UIViewRepresentable
#else
import AppKit
public typealias TangramPlatformView = NSView
typealias TangramRepresentable = NSViewRepresentable
#endif

/// A bot's avatar.
///
/// At rest it is one still picture. When the state changes, the tiles fly to
/// their new places; then a working bot plays a film that was drawn once
/// (Core Animation plays it, the app does nothing per frame), and a bot at
/// rest is a still picture again. All of it is drawn into a layer of its own,
/// so SwiftUI never measures the window again for a frame (docs/DECISIONS.md, D36).
public struct TangramView: View {
    public enum Motion: Sendable {
        /// Never moves. The only one that works in widgets.
        case still
        /// Moves when the state changes and while the bot works.
        case calm
        /// Also moves at rest: blinks, a tail, a sail. For a window where the bot is the subject.
        case lively
    }

    var look: TangramLook
    var state: TangramState
    var level: Double
    var motion: Motion
    var touch: Bool

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// The state at first sight. While it lasts, a still picture is enough.
    @State private var first: TangramState?
    @State private var moved = false

    /// `level` (0…1) is the voice. With `touch` the bot looks at the pointer,
    /// and its tiles can be pulled out.
    public init(look: TangramLook, state: TangramState = .idle, level: Double = 0, motion: Motion = .calm, touch: Bool = false) {
        self.look = look
        self.state = state
        self.level = level
        self.motion = motion
        self.touch = touch
    }

    public var body: some View {
        ZStack {
            if state.showsPicture, let image = look.own?.picture.flatMap(TangramPicture.image) {
                TangramPicture(image: image, state: state, level: level).transition(change)
            } else {
                tiles.transition(change)
            }
        }
        .animation(motion == .still ? nil : .easeOut(duration: 0.22), value: state.showsPicture)
        .aspectRatio(1, contentMode: .fit)
        .onAppear { if first == nil { first = state } }
        .onChange(of: state) { moved = true }
        .accessibilityHidden(true)
    }

    /// Between the picture and the tiles.
    private var change: AnyTransition {
        look.own?.picture == nil ? .identity : reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.8))
    }

    /// Behind a picture is no figure to fly from: there the solved puzzle falls apart.
    private var start: TangramState { look.own?.picture != nil && moved ? .done : first ?? state }

    private var tiles: some View {
        Group {
            if motion == .still || reduceMotion {
                still
            } else if motion == .calm, !touch, !moved, state.isCalm, first == nil || first == state {
                still
            } else {
                TangramLayer(look: look.tiles, state: state, level: level, lively: motion == .lively, touch: touch, first: start)
            }
        }
    }

    private var still: some View {
        Canvas(rendersAsynchronously: false) { gc, size in
            let side = min(size.width, size.height), scale = gc.environment.displayScale
            var figure = TangramFigure(look: look, state: state)
            if level > 0 { figure.level = level; figure.snap(to: state, time: 0) }
            gc.withCGContext { c in
                c.translateBy(x: (size.width - side) / 2, y: (size.height - side) / 2)
                figure.draw(in: c, side: side, scale: scale)
            }
        }
    }
}

/// The seven shades of a look, as a small solved puzzle.
public struct TangramSwatch: View {
    var look: TangramLook
    public init(look: TangramLook) { self.look = look }

    public var body: some View {
        Canvas { gc, size in
            let k = min(size.width, size.height) / 2.8284
            for (i, p) in Pose.square.pieces.enumerated() {
                var tile = Path()
                tile.addLines(Tile.corners[i].map { corner in
                    let q = p.place(corner)
                    return CGPoint(x: size.width / 2 + q.x * k, y: size.height / 2 - q.y * k)
                })
                tile.closeSubpath()
                let color = look.shades[i].cg()
                gc.fill(tile, with: .color(Color(cgColor: color)))
                gc.stroke(tile, with: .color(Color(cgColor: color)), lineWidth: 0.5)
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
        .accessibilityHidden(true)
    }
}

extension TangramLook {
    /// For views that know the bot's colors as SwiftUI colors. A shape that
    /// is missing or unknown comes from the seed.
    public init(shape: String?, colors: [Color], seed: Int, own: TangramOwn? = nil) {
        self.init(shape: TangramShape(named: shape) ?? TangramShape(seed: seed), colors: colors.map {
            let c = $0.resolve(in: EnvironmentValues())
            return TangramColor(Double(c.red), Double(c.green), Double(c.blue))
        }, seed: seed, own: own)
    }
}

private struct TangramLayer: TangramRepresentable {
    var look: TangramLook
    var state: TangramState
    var level: Double
    var lively: Bool
    var touch: Bool
    var first: TangramState

    private func make() -> TangramHost {
        let v = TangramHost(look: look, state: first)
        update(v)
        return v
    }

    private func update(_ v: TangramHost) { v.show(look: look, state: state, level: level, lively: lively, touch: touch) }

    #if canImport(UIKit)
    func makeUIView(context: Context) -> TangramHost { make() }
    func updateUIView(_ v: TangramHost, context: Context) { update(v) }
    #else
    func makeNSView(context: Context) -> TangramHost { make() }
    func updateNSView(_ v: TangramHost, context: Context) { update(v) }
    #endif
}

/// Draws one figure into a layer: live while something changes, then as a
/// film or as a still picture.
public final class TangramHost: TangramPlatformView {
    /// How the picture moves.
    private enum Mode {
        case still
        case live(CADisplayLink)
        /// What the film shows. The host's `state` can already be the next one.
        case film(TangramState)
    }

    private var figure: TangramFigure
    private let picture = CALayer()
    private var canvas: TangramCanvas?
    private var mode = Mode.still
    /// Draws the film that follows, while the tiles still move live.
    private var filming: Task<Void, Never>?
    private var last = 0.0
    private var rate: Float = 0

    /// What the tiles show, and what they shall show next.
    private var state: TangramState
    private var wanted: TangramState
    private var changed = 0.0
    private var upcoming: Task<Void, Never>?

    private var lively = false
    private var touch = false
    private var hovers = false

    init(look: TangramLook, state: TangramState) {
        figure = TangramFigure(look: look, state: state, time: CACurrentMediaTime())
        self.state = state
        wanted = state
        super.init(frame: .zero)
        picture.contentsGravity = .resizeAspect
        #if canImport(UIKit)
        isUserInteractionEnabled = false
        layer.addSublayer(picture)
        #else
        wantsLayer = true
        layer?.masksToBounds = false
        layer?.addSublayer(picture)
        #endif
    }

    required init?(coder: NSCoder) { nil }

    // MARK: What to show

    func show(look: TangramLook, state new: TangramState, level: Double, lively: Bool, touch: Bool) {
        if figure.look != look {
            let sameShape = figure.look.shape == look.shape && figure.look.own == look.own
            figure.look = look
            stopFilm()
            if sameShape { draw() }
            start()
        }
        figure.level = level
        if self.lively != lively {
            self.lively = lively
            figure.liveliness = lively ? 1 : 0
            start()
        }
        if self.touch != touch {
            self.touch = touch
            #if canImport(UIKit)
            isUserInteractionEnabled = touch
            #else
            updateTrackingAreas()
            #endif
        }
        if new != wanted {
            wanted = new
            turn()
        }
        if new == .speaking || new == .listening { start() }
    }

    /// Goes to the wanted state. Tools follow each other quickly, so each
    /// picture stays for a moment.
    private func turn() {
        upcoming?.cancel()
        upcoming = nil
        guard state != wanted else { return }
        let now = CACurrentMediaTime()
        if state.isWork, wanted.isWork || wanted == .idle {
            let wait = 1.1 - (now - changed)
            if changed > 0, wait > 0 { return later(wait) { $0.turn() } }
        }
        // Work that ended well: the solved puzzle for a moment, then the bot itself.
        let praise = state.isWork && wanted == .idle && window != nil
        state = praise ? .done : wanted
        changed = now
        stopFilm()
        start()
        if praise { later(1.5) { $0.turn() } }
    }

    private func later(_ seconds: Double, _ act: @escaping (TangramHost) -> Void) {
        upcoming = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled, let self else { return }
            act(self)
        }
    }

    // MARK: Frames

    /// For the benchmark (Tools/TangramBench).
    public private(set) static var framesDrawn = 0

    private var pixelScale: Double {
        #if canImport(UIKit)
        return Double(traitCollection.displayScale)
        #else
        return Double(window?.backingScaleFactor ?? 2)
        #endif
    }

    /// Another window or app is in use.
    private var inBackground: Bool {
        #if canImport(UIKit)
        return false
        #else
        return NSApp.isActive ? window?.isMainWindow == false && window?.isKeyWindow == false : window?.screen != nil
        #endif
    }

    /// A very large one (voice mode) needs no more than this many pixels.
    private var drawScale: Double { min(pixelScale, max(1, 640 / max(1, side))) }

    private var side: Double { min(bounds.width, bounds.height).rounded() }

    private func place() {
        guard window != nil, side > 0 else { return stop() }
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        picture.frame = CGRect(x: (bounds.width - side) / 2, y: (bounds.height - side) / 2, width: side, height: side)
        CATransaction.commit()
        if canvas?.pixels != Int((side * drawScale).rounded()) {
            canvas = TangramCanvas(side: side, scale: drawScale)
            stopFilm()
            draw()
        }
        // Core Animation drops the film of a layer that left the screen.
        if case .film = mode, picture.animation(forKey: "film") == nil { stopFilm() }
        start()
    }

    private func draw() {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        picture.contents = canvas?.image(figure)
        CATransaction.commit()
    }

    /// Ends what moved until now and begins the next.
    private func go(to next: Mode) {
        switch mode {
        case .still: break
        case .live(let link): link.invalidate()
        case .film(let shown):
            // The live tiles go on where the film is.
            figure.warmUp(shown, until: CACurrentMediaTime())
            draw()
            picture.removeAnimation(forKey: "film")
        }
        mode = next
    }

    private func start() {
        guard case .still = mode, window != nil, canvas != nil else { return }
        #if canImport(UIKit)
        let l = CADisplayLink(target: self, selector: #selector(frame(_:)))
        #else
        // A view's own link stops while the window is covered, which is right.
        // It never runs in a window outside the screen (MacShots, TangramBench).
        let l = (window?.screen == nil ? NSScreen.main?.displayLink(target: self, selector: #selector(frame(_:))) : nil)
            ?? displayLink(target: self, selector: #selector(frame(_:)))
        #endif
        rate = 0
        last = 0
        l.add(to: .main, forMode: .common)
        go(to: .live(l))
    }

    private func stop() {
        stopFilm()
        go(to: .still)
    }

    @objc private func frame(_ l: CADisplayLink) {
        let now = CACurrentMediaTime()
        let dt = last == 0 ? 1.0 / 60 : min(0.05, now - last)
        last = now
        figure.step(to: state, time: now, dt: dt)
        draw()
        Self.framesDrawn += 1

        let settled = figure.isSettled || now - changed > 1.4
        let quiet = figure.held == nil && !hovers
        if quiet, settled, inBackground, state != .speaking, state != .listening, !(state.isFilm && filmFits) {
            // Nobody works in this window: a large avatar waits.
            return go(to: .still)
        }
        if quiet, settled, state.isFilm, filmFits { film() }
        if quiet, figure.isSettled, state.isCalm, !lively {
            // At rest: one last, exact picture.
            figure.pointer = .zero
            figure.snap(to: state, time: now)
            draw()
            return go(to: .still)
        }
        // Full speed for what flies and for a voice; half of it is enough for calm motion.
        let fast = !settled || !quiet || state == .speaking || state == .listening
        let want: Float = fast && side <= 200 ? 60 : 30
        if want != rate {
            rate = want
            l.preferredFrameRateRange = CAFrameRateRange(minimum: want / 2, maximum: want, preferred: want)
        }
    }

    // MARK: Film

    private static let films = TangramFilms()

    /// A film of a large avatar would take many megabytes, so that one stays
    /// live. There is only one on the screen.
    private var filmFits: Bool {
        guard let canvas else { return false }
        return TangramFilm.bytes(state, pixels: canvas.pixels) <= 17_000_000
    }

    private func film() {
        guard let canvas, filming == nil else { return }
        let look = figure.look, state = state, side = side, scale = drawScale
        let key = TangramFilm.Key(look: look, state: state, pixels: canvas.pixels)
        if let film = Self.films[key] { return play(film) }
        filming = Task(priority: .utility) { [weak self] in
            let film = await TangramFilm.draw(look: look, state: state, side: side, scale: scale)
            guard let film, !Task.isCancelled, let self else { return }
            Self.films[key] = film
            self.filming = nil
            self.play(film)
        }
    }

    private func play(_ film: TangramFilm) {
        guard film.frames.count > 1, window != nil else { return }
        go(to: .film(state))
        let a = CAKeyframeAnimation(keyPath: "contents")
        a.values = film.frames
        a.calculationMode = .discrete
        a.duration = film.seconds
        // The film goes on where the live tiles are.
        a.timeOffset = CACurrentMediaTime().truncatingRemainder(dividingBy: film.seconds)
        a.repeatCount = .infinity
        a.isRemovedOnCompletion = false
        picture.add(a, forKey: "film")
    }

    /// The film is not wanted any more, also one that is still being drawn.
    private func stopFilm() {
        filming?.cancel()
        filming = nil
        if case .film = mode { go(to: .still) }
    }

    // MARK: Touch

    private func unit(_ q: CGPoint) -> SIMD2<Double> {
        let f = picture.frame
        guard f.width > 0 else { return .zero }
        let x = (q.x - f.minX) / f.width, y = (q.y - f.minY) / f.height
        #if canImport(UIKit)
        return SIMD2(x, y)
        #else
        return SIMD2(x, isFlipped ? y : 1 - y)
        #endif
    }

    #if !canImport(UIKit)
    private var watch: [any NSObjectProtocol] = []
    #endif
    private var grab = SIMD2<Double>(0, 0)
    private var pressed = SIMD2<Double>(0, 0)

    private func look(at q: SIMD2<Double>?) {
        hovers = q != nil
        figure.pointer = q.map { SIMD2(max(-1, min(1, $0.x * 2 - 1)), max(-1, min(1, 1 - $0.y * 2))) } ?? .zero
        stopFilm()
        start()
    }

    private func press(_ q: SIMD2<Double>) {
        look(at: q)
        pressed = q
        let p = figure.place(q)
        guard let i = figure.tile(at: p) else { return }
        grab = SIMD2(figure.pieces[i].at.x, figure.pieces[i].at.y) - p
        figure.held = (i, p + grab)
    }

    private func drag(_ q: SIMD2<Double>) {
        look(at: q)
        if let held = figure.held { figure.held = (held.tile, figure.place(q) + grab) }
    }

    private func release(_ q: SIMD2<Double>?) {
        figure.held = nil
        if let q, abs(q.x - pressed.x) + abs(q.y - pressed.y) < 0.03 { figure.hop() }
        start()
    }

    #if canImport(UIKit)
    public override func layoutSubviews() { super.layoutSubviews(); place() }
    public override func didMoveToWindow() { super.didMoveToWindow(); place() }
    public override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) { if let t = touches.first { press(unit(t.location(in: self))) } }
    public override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) { if let t = touches.first { drag(unit(t.location(in: self))) } }
    public override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) { release(touches.first.map { unit($0.location(in: self)) }); look(at: nil) }
    public override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) { release(nil); look(at: nil) }
    #else
    public override func layout() { super.layout(); place() }
    public override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        watch.forEach(NotificationCenter.default.removeObserver)
        watch = []
        if let window {
            // Goes on when the window is in use again.
            for name in [NSWindow.didBecomeKeyNotification, NSWindow.didBecomeMainNotification] {
                watch.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.start() }
                })
            }
        }
        place()
    }
    public override func viewDidChangeBackingProperties() { super.viewDidChangeBackingProperties(); place() }
    /// A click goes to the row or button behind, unless the bot can be touched.
    public override func hitTest(_ point: NSPoint) -> NSView? { touch ? super.hitTest(point) : nil }
    public override var mouseDownCanMoveWindow: Bool { false }
    public override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    public override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        if touch { addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self)) }
    }
    private func unit(_ e: NSEvent) -> SIMD2<Double> { unit(convert(e.locationInWindow, from: nil)) }
    public override func mouseMoved(with event: NSEvent) { look(at: unit(event)) }
    public override func mouseExited(with event: NSEvent) { if figure.held == nil { look(at: nil) } }
    public override func mouseDown(with event: NSEvent) { press(unit(event)) }
    public override func mouseDragged(with event: NSEvent) { drag(unit(event)) }
    public override func mouseUp(with event: NSEvent) {
        let q = unit(event)
        release(q)
        if q.x < 0 || q.y < 0 || q.x > 1 || q.y > 1 { look(at: nil) }
    }
    #endif
}
