import AcornBlob
import SwiftUI

// MARK: - Status

extension BotState {
    public var color: Color {
        switch self {
        case .idle: return AcornColor.moss
        case .thinking, .working: return AcornColor.accent
        case .waitingApproval: return AcornColor.amber
        case .offline: return AcornColor.inkTertiary
        case .error: return AcornColor.rust
        }
    }

    public var label: String {
        switch self {
        case .idle: return "Idle"
        case .thinking: return "Thinking"
        case .working: return "Working"
        case .waitingApproval: return "Needs approval"
        case .offline: return "Offline"
        case .error: return "Error"
        }
    }
}

#if os(macOS)
typealias PlatformView = NSView
public typealias PlatformRepresentable = NSViewRepresentable
#else
typealias PlatformView = UIView
public typealias PlatformRepresentable = UIViewRepresentable
#endif

/// A ring that grows out of a status dot and fades, again and again. The
/// system's render server runs the animation, so it costs the app nothing.
struct PulseRing: PlatformRepresentable {
    var color: Color
    var dot: CGFloat

    final class Host: PlatformView {
        let ring = CALayer()
        var dot: CGFloat = 8 { didSet { place() } }

        func setUp() {
            #if os(macOS)
            wantsLayer = true
            layer?.masksToBounds = false
            layer?.addSublayer(ring)
            #else
            isUserInteractionEnabled = false
            layer.addSublayer(ring)
            #endif
        }

        func place() {
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            ring.bounds = CGRect(x: 0, y: 0, width: dot, height: dot)
            ring.position = CGPoint(x: bounds.midX, y: bounds.midY)
            ring.cornerRadius = dot / 2
            CATransaction.commit()
            start()
        }

        /// Core Animation drops animations of a layer that leaves the screen,
        /// so this runs again whenever the view is placed or shown.
        func start() {
            guard window != nil, ring.animation(forKey: "pulse") == nil else { return }
            let scale = CABasicAnimation(keyPath: "transform.scale")
            scale.fromValue = 1
            scale.toValue = 2.2
            let fade = CABasicAnimation(keyPath: "opacity")
            fade.fromValue = 0.8
            fade.toValue = 0
            let group = CAAnimationGroup()
            group.animations = [scale, fade]
            group.duration = 1.3
            group.repeatCount = .infinity
            group.timingFunction = CAMediaTimingFunction(name: .easeOut)
            group.isRemovedOnCompletion = false
            ring.opacity = 0
            ring.add(group, forKey: "pulse")
        }

        #if os(macOS)
        override func layout() { super.layout(); place() }
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); start() }
        #else
        override func layoutSubviews() { super.layoutSubviews(); place() }
        override func didMoveToWindow() { super.didMoveToWindow(); start() }
        #endif
    }

    private func make() -> Host {
        let v = Host()
        v.setUp()
        update(v)
        return v
    }

    private func update(_ v: Host) {
        #if os(macOS)
        v.ring.backgroundColor = NSColor(color).withAlphaComponent(0.45).cgColor
        #else
        v.ring.backgroundColor = UIColor(color).withAlphaComponent(0.45).cgColor
        #endif
        if v.dot != dot { v.dot = dot }
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { make() }
    func updateNSView(_ v: Host, context: Context) { update(v) }
    #else
    func makeUIView(context: Context) -> Host { make() }
    func updateUIView(_ v: Host, context: Context) { update(v) }
    #endif
}

/// A turning ring for work that goes on. The system's small spinner on the
/// Mac takes no colour and cannot be seen in dark. A layer, like PulseRing:
/// it costs the app nothing, however long the work takes.
struct SpinnerRing: View {
    var color: Color
    var size: CGFloat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        SpinnerLayer(color: color, turns: !reduceMotion).frame(width: size, height: size).allowsHitTesting(false)
    }
}

private struct SpinnerLayer: PlatformRepresentable {
    var color: Color
    var turns: Bool

    final class Host: PlatformView {
        let ring = CAShapeLayer()
        var turns = true { didSet { if turns { start() } else { ring.removeAnimation(forKey: "turn") } } }

        func setUp() {
            ring.fillColor = nil
            ring.lineCap = .round
            ring.strokeEnd = 0.7
            #if os(macOS)
            wantsLayer = true
            layer?.addSublayer(ring)
            #else
            isUserInteractionEnabled = false
            layer.addSublayer(ring)
            #endif
        }

        func place() {
            let side = min(bounds.width, bounds.height), line = max(1.4, side * 0.15)
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            ring.bounds = CGRect(x: 0, y: 0, width: side, height: side)
            ring.position = CGPoint(x: bounds.midX, y: bounds.midY)
            ring.lineWidth = line
            ring.path = CGPath(ellipseIn: ring.bounds.insetBy(dx: line / 2, dy: line / 2), transform: nil)
            CATransaction.commit()
            start()
        }

        func start() {
            guard turns, window != nil, ring.animation(forKey: "turn") == nil else { return }
            let turn = CABasicAnimation(keyPath: "transform.rotation.z")
            turn.fromValue = 0
            #if os(macOS)
            turn.toValue = -2 * Double.pi   // y points up: this is clockwise
            #else
            turn.toValue = 2 * Double.pi
            #endif
            turn.duration = 1.1
            turn.repeatCount = .infinity
            turn.isRemovedOnCompletion = false
            ring.add(turn, forKey: "turn")
        }

        #if os(macOS)
        override func layout() { super.layout(); place() }
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); start() }
        #else
        override func layoutSubviews() { super.layoutSubviews(); place() }
        override func didMoveToWindow() { super.didMoveToWindow(); start() }
        #endif
    }

    private func make(_ context: Context) -> Host {
        let v = Host()
        v.setUp()
        update(v, context)
        return v
    }

    private func update(_ v: Host, _ context: Context) {
        v.ring.strokeColor = color.resolve(in: context.environment).cgColor
        if v.turns != turns { v.turns = turns }
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { make(context) }
    func updateNSView(_ v: Host, context: Context) { update(v, context) }
    #else
    func makeUIView(context: Context) -> Host { make(context) }
    func updateUIView(_ v: Host, context: Context) { update(v, context) }
    #endif
}

/// A small status dot; pulses while the bot is busy.
public struct StatusDot: View {
    public var state: BotState
    public var size: CGFloat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(state: BotState, size: CGFloat = 8) {
        self.state = state
        self.size = size
    }

    public var body: some View {
        Circle()
            .fill(state.color)
            .frame(width: size, height: size)
            .background {
                if state.isBusy && !reduceMotion {
                    // A Core Animation layer, not a SwiftUI animation. A repeating
                    // SwiftUI animation takes hold of every layout change of the
                    // same moment and repeats that too (the whole thread slid back
                    // and forth for ever), and a clock-driven one lays the window
                    // out again at every frame: a bot that works for an hour would
                    // cost a seventh of a CPU core for that hour.
                    PulseRing(color: state.color, dot: size)
                        .frame(width: size * 2.4, height: size * 2.4)
                        .allowsHitTesting(false)
                }
            }
            .accessibilityLabel(state.label)
    }
}

// MARK: - Errors

/// Shows an error the way the server wrote it: message, then hint.
public struct ErrorMessageView: View {
    public var error: AcornError
    public var retry: (() -> Void)?

    public init(_ error: AcornError, retry: (() -> Void)? = nil) {
        self.error = error
        self.retry = retry
    }

    public var body: some View {
        HStack(alignment: .top, spacing: Space.s) {
            Image(systemName: "exclamationmark.triangle.fill")
                .accessibilityLabel("Error")
                .foregroundStyle(AcornColor.rust)
                .font(.system(size: 13, weight: .semibold))
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 3) {
                Text(error.message).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("error.message")
                if let hint = error.hint, !hint.isEmpty {
                    Text(LocalizedStringKey(hint)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            // A window asks for the smallest size of its content. Without a
            // least width the words stand in a column of single letters there,
            // and above the message field that made the window far too high.
            .frame(minWidth: 180, maxWidth: .infinity, alignment: .leading)
            .textSelection(.enabled)
            if let retry {
                Button("Try Again", action: retry).buttonStyle(.acornSecondary(small: true))
            }
        }
        .padding(Space.m)
        .acornSurface(AcornColor.rust.opacity(0.08), radius: Radius.m, stroke: AcornColor.rust.opacity(0.22))
    }
}

/// A transient banner for background errors (auto-dismisses).
public struct ErrorToast: View {
    @Binding var error: AcornError?

    public init(error: Binding<AcornError?>) { _error = error }

    public var body: some View {
        if let e = error {
            HStack(spacing: Space.s) {
                Image(systemName: "exclamationmark.circle.fill").foregroundStyle(AcornColor.rust)
                VStack(alignment: .leading, spacing: 1) {
                    Text(e.message).font(.acornCallout.weight(.semibold))
                    if let hint = e.hint { Text(LocalizedStringKey(hint)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                }
                Spacer(minLength: 0)
                Button { error = nil } label: { Image(systemName: "xmark").font(.system(size: 10, weight: .bold)) }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                    .accessibilityLabel("Dismiss")
            }
            .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
            .frame(maxWidth: 460)
            .acornFloating(in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            .padding(Space.m)
            // Comes down 8 points. `.move(edge: .top)` moved it by its whole
            // height, over the toolbar.
            .transition(Motion.reduced ? .opacity : .toastFromTop)
            .task(id: e) {
                Speak.now(e)
                try? await Task.sleep(for: .seconds(6))
                error = nil
            }
        }
    }
}

// MARK: - Offline banner

/// Shows when the live connection is down, with a reconnect button.
public struct ConnectionBanner: View {
    public var state: StreamState
    public var reconnect: () -> Void

    public init(state: StreamState, reconnect: @escaping () -> Void) {
        self.state = state
        self.reconnect = reconnect
    }

    public var body: some View {
        // Opens in place: a fade alone drew the banner over the content
        // while the content was still moving down.
        switch state {
        case .waiting(let retryAt, let attempt, let error) where attempt >= 2:
            banner(icon: "wifi.slash", title: error?.message ?? "Offline", detail: retryText(retryAt), showButton: true)
                .transition(.reveal)
        case .unauthorized:
            banner(icon: "key.slash", title: "This device was signed out.", detail: "Pair it again from Settings › Server & Devices.", showButton: false)
                .transition(.reveal)
        default:
            EmptyView()
        }
    }

    private func retryText(_ date: Date) -> String {
        "Reconnecting " + date.formatted(.relative(presentation: .named))
    }

    @ViewBuilder private func words(_ title: String, _ detail: @escaping () -> String) -> some View {
        Text(title).font(.acornCallout.weight(.semibold))
        TimelineView(.periodic(from: .now, by: 1)) { _ in
            Text(detail()).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    private func banner(icon: String, title: String, detail: @escaping @autoclosure () -> String, showButton: Bool) -> some View {
        HStack(spacing: Space.s) {
            Image(systemName: icon).foregroundStyle(AcornColor.amber)
            // One line where it fits, else two: a phone broke the words apart.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Space.s) { words(title, detail) }.lineLimit(1)
                VStack(alignment: .leading, spacing: 1) { words(title, detail) }
            }
            Spacer(minLength: 0)
            if showButton {
                Button("Reconnect", action: reconnect).buttonStyle(.acornSecondary(small: true)).fixedSize()
            }
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s)
        .background(AcornColor.amber.opacity(0.10))
        .overlay(alignment: .bottom) { Rectangle().fill(AcornColor.amber.opacity(0.25)).frame(height: 1) }
        .onAppear { Speak.now(title, urgent: true) }
        .onDisappear { if case .connected = state { Speak.now("Connected again") } }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Empty states and skeletons

public struct EmptyStateView<Actions: View>: View {
    var symbol: String?
    var avatar: Avatar?
    var title: String
    var message: String
    var actions: Actions

    public init(symbol: String? = nil, avatar: Avatar? = nil, title: String, message: String, @ViewBuilder actions: () -> Actions = { EmptyView() }) {
        self.symbol = symbol
        self.avatar = avatar
        self.title = title
        self.message = message
        self.actions = actions()
    }

    public var body: some View {
        VStack(spacing: Space.m) {
            if let avatar {
                BlobView(avatar: avatar, mood: .idle).frame(width: 84, height: 84)
            } else if let symbol {
                Image(systemName: symbol)
                    .font(.system(size: 30, weight: .light))
                    .foregroundStyle(AcornColor.accent)
                    .frame(width: textScaled(64), height: textScaled(64))
                    .background(AcornColor.accentSoft, in: Circle())
            }
            Text(title).font(.acornDisplay(22)).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
            Text(message).font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center).frame(maxWidth: 360)
            actions.padding(.top, Space.xs)
        }
        .padding(Space.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The page of a new server, where nothing works before there is a bot.
struct FirstBotState: View {
    var symbol: String
    var message: String
    @Environment(AppModel.self) private var app

    var body: some View {
        EmptyStateView(symbol: symbol, title: "First, make a bot", message: message) {
            Button { app.showsNewBot = true } label: { Label("Create a Bot", systemImage: "plus") }.buttonStyle(.acornPrimary(small: true))
        }
        .frame(maxWidth: .infinity)
    }
}

/// Text in a list that may be very long: its first lines, and a button for the rest.
struct FoldingText: View {
    var text: AttributedString
    var lines = 8
    @State private var isOpen = false

    init(_ text: AttributedString, lines: Int = 8) {
        self.text = text
        self.lines = lines
    }
    init(_ text: String, lines: Int = 8) { self.init(AttributedString(text), lines: lines) }

    /// About 60 letters make a line; a little more is not worth a button.
    private var isLong: Bool { text.characters.count > (lines + 2) * 60 || text.characters.count { $0.isNewline } > lines + 2 }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(text).lineLimit(isLong && !isOpen ? lines : nil).fixedSize(horizontal: false, vertical: true)
            if isLong { Button(isOpen ? "Show Less" : "Show More") { Motion.toggle(opening: !isOpen) { isOpen.toggle() } }.buttonStyle(.acornLink) }
        }
    }
}

/// Shimmering placeholder blocks while content loads.
public struct SkeletonBlock: View {
    var width: CGFloat?
    var height: CGFloat
    var radius: CGFloat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(width: CGFloat? = nil, height: CGFloat = 12, radius: CGFloat = 5) {
        self.width = width
        self.height = height
        self.radius = radius
    }

    public var body: some View {
        RoundedRectangle(cornerRadius: radius, style: .continuous)
            .fill(AcornColor.hairline)
            .overlay {
                // Driven by the clock, see StatusDot: `withAnimation(.repeatForever)`
                // in onAppear made every layout change of that moment repeat for ever.
                TimelineView(.animation(minimumInterval: 1 / 30, paused: reduceMotion)) { ctx in
                    let phase = -1 + 2 * ctx.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.4) / 1.4
                    GeometryReader { g in
                        LinearGradient(colors: [.clear, AcornColor.surface.opacity(0.7), .clear], startPoint: .leading, endPoint: .trailing)
                            .frame(width: g.size.width * 0.6)
                            .offset(x: phase * g.size.width * 1.6)
                    }
                }
                .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
            }
            .frame(width: width, height: height)
            .accessibilityHidden(true)
    }
}

/// Placeholder rows for a list that is loading.
public struct SkeletonRows: View {
    var count: Int
    var avatar: Bool
    public init(count: Int = 5, avatar: Bool = true) {
        self.count = count
        self.avatar = avatar
    }
    public var body: some View {
        VStack(alignment: .leading, spacing: Space.l) {
            ForEach(0..<count, id: \.self) { i in
                HStack(spacing: Space.m) {
                    if avatar { SkeletonBlock(width: 32, height: 32, radius: 16) }
                    VStack(alignment: .leading, spacing: 6) {
                        SkeletonBlock(width: CGFloat(110 + (i * 37) % 60), height: 11)
                        SkeletonBlock(width: CGFloat(160 + (i * 53) % 90), height: 9)
                    }
                }
            }
        }
        .padding(Space.l)
        .accessibilityLabel("Loading")
    }
}

/// Three dots that breathe — the bot is writing.
public struct TypingDots: View {
    var color: Color
    public init(color: Color = AcornColor.inkTertiary) { self.color = color }
    public var body: some View {
        // Three 6 pt dots with 4 pt between them; 2 pt of room above for the
        // hop. Layers, not SwiftUI: see LayerAnimations.swift.
        TypingDotsLayer(color: color)
            .frame(width: textScaled(26), height: 10)
            .accessibilityLabel("Writing")
    }
}

// MARK: - Chips, keycaps, labels

/// A rounded chip, used for brain, model and option pickers.
public struct Chip: View {
    var title: String
    var icon: String?
    var tint: Color?
    var isOn: Bool
    /// An answer to choose: all of its text shows, on more lines when it is long.
    var wraps: Bool

    public init(_ title: String, icon: String? = nil, tint: Color? = nil, isOn: Bool = false, wraps: Bool = false) {
        self.wraps = wraps
        self.title = title
        self.icon = icon
        self.tint = tint
        self.isOn = isOn
    }

    public var body: some View {
        let content = HStack(alignment: wraps ? .firstTextBaseline : .center, spacing: 5) {
            if let icon { Image(systemName: icon).font(.system(size: 10.5, weight: .semibold)) }
            Text(title).font(.acornCaption.weight(.medium)).lineLimit(wraps ? nil : 1).multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: wraps)
        }
        .padding(.horizontal, 9).padding(.vertical, 4.5)
        .foregroundStyle(isOn ? AcornColor.accent : (tint ?? AcornColor.inkSecondary))
        let fill = isOn ? AcornColor.accentSoft : AcornColor.control, stroke = isOn ? AcornColor.accent.opacity(0.35) : AcornColor.hairline
        // One line high it is a pill; higher, a box with round corners.
        if wraps { content.acornSurface(fill, radius: 12, stroke: stroke) } else { content.acornPill(fill, stroke: stroke) }
    }
}

/// The arrow at the end of a row that opens a page.
public struct RowChevron: View {
    public init() {}
    public var body: some View {
        Image(systemName: "chevron.right").font(.system(size: 10.5, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityHidden(true)
    }
}

/// The two arrows of a control that opens a list of choices.
public struct PopUpChevron: View {
    public init() {}
    public var body: some View {
        Image(systemName: "chevron.up.chevron.down").font(.system(size: 8, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityHidden(true)
    }
}

/// Shows a keyboard shortcut like ⌘K.
public struct KeyCap: View {
    var keys: String
    /// Darker, for a page where the keys are what the reader came for.
    var prominent: Bool
    public init(_ keys: String, prominent: Bool = false) {
        self.keys = keys
        self.prominent = prominent
    }
    public var body: some View {
        // Without the selector iOS draws the return key as an emoji.
        Text(keys.replacingOccurrences(of: "↩", with: "↩\u{FE0E}"))
            .font(.system(size: prominent ? 11.5 : 10.5, weight: .medium, design: .rounded))
            .foregroundStyle(prominent ? AcornColor.inkSecondary : AcornColor.inkTertiary)
            .padding(.horizontal, 5).padding(.vertical, 1.5)
            .acornSurface(AcornColor.control, radius: Radius.xs)
    }
}

/// A count badge.
public struct CountBadge: View {
    /// What the count means. It decides the fill and the text that reads on it.
    public enum Kind {
        /// Something new.
        case news
        /// Something waits for an answer.
        case waiting
        /// New, but muted.
        case quiet
    }

    var count: Int
    var kind: Kind
    public init(_ count: Int, _ kind: Kind = .news) {
        self.count = count
        self.kind = kind
    }

    private var fill: Color {
        switch kind {
        case .news: AcornColor.accent
        case .waiting: AcornColor.amber
        case .quiet: AcornColor.inkTertiary
        }
    }

    public var body: some View {
        if count > 0 {
            Text(count > 99 ? "99+" : "\(count)")
                .font(.system(size: 10.5, weight: .bold, design: .rounded))
                .monospacedDigit()
                .foregroundStyle(kind == .news ? AcornColor.onAccent : kind == .waiting ? AcornColor.onTint : .white)
                .padding(.horizontal, 5.5).frame(minWidth: textScaled(17), minHeight: textScaled(17))
                .background(fill, in: Capsule())
        }
    }
}

/// A risk badge for approvals.
public struct RiskBadge: View {
    var risk: Risk
    public init(_ risk: Risk) { self.risk = risk }
    public var body: some View {
        let (label, color): (String, Color) = switch risk {
        case .low: ("Low risk", AcornColor.moss)
        case .medium: ("Medium risk", AcornColor.amber)
        case .high: ("High risk", AcornColor.rust)
        }
        Text(label)
            .font(.acornMicro)
            .foregroundStyle(color)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(color.opacity(0.12), in: Capsule())
    }
}

// MARK: - Buttons

public struct AcornPrimaryButtonStyle: ButtonStyle {
    var small: Bool
    /// Destroys something: red instead of the accent.
    var danger = false
    @Environment(\.isEnabled) private var isEnabled

    public func makeBody(configuration: Configuration) -> some View {
        let tint = danger ? AcornColor.rust : AcornColor.accent
        configuration.label
            .font(small ? .acornCallout.weight(.semibold) : .acornBody.weight(.semibold))
            .foregroundStyle(danger ? AcornColor.onTint : AcornColor.onAccent)
            .padding(.horizontal, small ? 10 : 16)
            .padding(.vertical, small ? 5 : 9)
            .frame(minHeight: small ? 24 : 34)
            .background(tint.opacity(isEnabled ? (configuration.isPressed ? 0.8 : 1) : 0.4), in: RoundedRectangle(cornerRadius: small ? Radius.s : Radius.m, style: .continuous))
            .scaleEffect(configuration.isPressed ? 0.97 : 1)
            .animation(Motion.quick, value: configuration.isPressed)
            .contentShape(Rectangle())
    }
}

public struct AcornSecondaryButtonStyle: ButtonStyle {
    var small: Bool
    var tint: Color?
    @Environment(\.isEnabled) private var isEnabled

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(small ? .acornCallout.weight(.medium) : .acornBody.weight(.medium))
            .foregroundStyle(tint ?? AcornColor.ink)
            .padding(.horizontal, small ? 10 : 14)
            .padding(.vertical, small ? 5 : 8)
            .frame(minHeight: small ? 24 : 34)
            .background((configuration.isPressed ? AcornColor.hairlineStrong : AcornColor.control).opacity(isEnabled ? 1 : 0.5),
                        in: RoundedRectangle(cornerRadius: small ? Radius.s : Radius.m, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: small ? Radius.s : Radius.m, style: .continuous).strokeBorder(AcornColor.hairline))
            .opacity(isEnabled ? 1 : 0.5)
            .scaleEffect(configuration.isPressed ? 0.97 : 1)
            .animation(Motion.quick, value: configuration.isPressed)
            .contentShape(Rectangle())
    }
}

public struct AcornIconButtonStyle: ButtonStyle {
    var size: CGFloat
    /// With words beside the symbol (a button of an `ActionBar`): as wide as they are.
    var hugs = false
    public func makeBody(configuration: Configuration) -> some View {
        IconButtonBody(configuration: configuration, size: size, hugs: hugs)
    }

    private struct IconButtonBody: View {
        var configuration: Configuration
        var size: CGFloat
        var hugs: Bool
        @State private var hovering = false

        var body: some View {
            configuration.label
                .font(hugs ? .acornCallout.weight(.medium) : .system(size: size * 0.48, weight: .medium))
                .foregroundStyle(hovering ? AcornColor.ink : AcornColor.inkSecondary)
                .padding(.horizontal, hugs ? 8 : 0)
                .frame(width: hugs ? nil : textScaled(size), height: textScaled(size))
                .background(configuration.isPressed ? AcornColor.hairlineStrong : hovering ? AcornColor.hairline : .clear,
                            in: RoundedRectangle(cornerRadius: hugs ? size / 2 : Radius.s, style: .continuous))
                .contentShape(Rectangle())
                .onHover { hovering = $0 }
        }
    }
}

/// Shows that a row or a tile answers: a soft veil under the pointer, a
/// stronger one while it is pressed. In a group the veil keeps a small
/// distance from the edges, so its corners follow those of the group.
struct RowVeil: ViewModifier {
    var isPressed = false
    var inset: CGFloat = 4
    var radius: CGFloat = Radius.m
    var isActive = true
    @State private var hovering = false
    @Environment(\.isEnabled) private var isEnabled

    func body(content: Content) -> some View {
        content
            .overlay {
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .fill(isPressed ? AcornColor.hairline : hovering && isEnabled && isActive ? AcornColor.hairline.opacity(0.5) : .clear)
                    .padding(inset)
                    .allowsHitTesting(false)
            }
            .onHover { hovering = $0 }
    }
}

/// A whole row or tile that is a button.
struct AcornRowButtonStyle: ButtonStyle {
    var inset: CGFloat = 4
    var radius: CGFloat = Radius.m
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .contentShape(Rectangle())
            .modifier(RowVeil(isPressed: configuration.isPressed, inset: inset, radius: radius))
    }
}

/// A word or two in the text that do something: "Show All", "Make Lead".
struct AcornLinkButtonStyle: ButtonStyle {
    var font: Font
    var tint: Color
    func makeBody(configuration: Configuration) -> some View { LinkBody(configuration: configuration, font: font, tint: tint) }

    private struct LinkBody: View {
        var configuration: Configuration
        var font: Font
        var tint: Color
        @State private var hovering = false
        @Environment(\.isEnabled) private var isEnabled

        var body: some View {
            configuration.label
                .font(font.weight(.medium)).foregroundStyle(tint)
                // Quiet's accent is almost the colour of the text.
                .underline(AcornTheme.current == .quiet, color: tint.opacity(0.45))
                .opacity(!isEnabled ? 0.5 : configuration.isPressed ? 0.55 : hovering ? 0.78 : 1)
                .contentShape(Rectangle())
                .onHover { hovering = $0 }
        }
    }
}

/// The last row of a list of settings: adds one more.
struct AddRow: View {
    var title: String
    var action: () -> Void
    init(_ title: String, action: @escaping () -> Void) {
        self.title = title
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Label(title, systemImage: "plus").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                .frame(maxWidth: .infinity, alignment: .leading).padding(12)
        }
        .buttonStyle(.acornRow)
    }
}

extension ButtonStyle where Self == AcornRowButtonStyle {
    static var acornRow: AcornRowButtonStyle { AcornRowButtonStyle() }
    static func acornRow(inset: CGFloat) -> AcornRowButtonStyle { AcornRowButtonStyle(inset: inset) }
    /// A box with corners of its own; the veil covers all of it.
    static func acornTile(_ radius: CGFloat) -> AcornRowButtonStyle { AcornRowButtonStyle(inset: 0, radius: radius) }
}

extension ButtonStyle where Self == AcornLinkButtonStyle {
    static var acornLink: AcornLinkButtonStyle { acornLink() }
    static func acornLink(_ font: Font = .acornCaption, tint: Color = AcornColor.accent) -> AcornLinkButtonStyle { AcornLinkButtonStyle(font: font, tint: tint) }
}

extension ButtonStyle where Self == AcornPrimaryButtonStyle {
    public static var acornPrimary: AcornPrimaryButtonStyle { AcornPrimaryButtonStyle(small: false) }
    public static func acornPrimary(small: Bool = false, danger: Bool = false) -> AcornPrimaryButtonStyle { AcornPrimaryButtonStyle(small: small, danger: danger) }
}

extension ButtonStyle where Self == AcornSecondaryButtonStyle {
    public static var acornSecondary: AcornSecondaryButtonStyle { AcornSecondaryButtonStyle(small: false, tint: nil) }
    public static func acornSecondary(small: Bool = false, tint: Color? = nil) -> AcornSecondaryButtonStyle { AcornSecondaryButtonStyle(small: small, tint: tint) }
}

extension ButtonStyle where Self == AcornIconButtonStyle {
    public static func acornIcon(size: CGFloat = 28) -> AcornIconButtonStyle { AcornIconButtonStyle(size: size) }
    /// A symbol with words, in an `ActionBar`.
    static var acornBar: AcornIconButtonStyle { AcornIconButtonStyle(size: 24, hugs: true) }
}

// MARK: - Misc

/// A titled group used in settings and inspectors.
public struct SettingsGroup<Content: View>: View {
    var title: String?
    var footer: String?
    var content: Content

    public init(_ title: String? = nil, footer: String? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.footer = footer
        self.content = content()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if let title { Text(title).acornSectionLabel().padding(.horizontal, Space.xs) }
            VStack(alignment: .leading, spacing: 0) { content }
                .environment(\.settingsGroupTitle, title)
                .frame(maxWidth: .infinity, alignment: .leading)
                .acornSurface()
                .modifier(SettingsMark(group: title))
            if let footer {
                Text(LocalizedStringKey(footer)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.horizontal, Space.xs)
            }
        }
    }
}

/// A row inside a SettingsGroup.
public struct SettingsRow<Trailing: View>: View {
    var icon: String?
    var iconTint: Color
    var title: String
    var subtitle: String?
    var trailing: Trailing
    @Environment(\.dynamicTypeSize) private var typeSize

    public init(icon: String? = nil, iconTint: Color = AcornColor.accent, title: String, subtitle: String? = nil, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.icon = icon
        self.iconTint = iconTint
        self.title = title
        self.subtitle = subtitle
        self.trailing = trailing()
    }

    public var body: some View {
        HStack(spacing: Space.m) {
            if let icon {
                SymbolTile(icon, tint: iconTint)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                if let subtitle { FoldingText(subtitle, lines: typeSize.isAccessibilitySize ? 8 : 3).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
            }
            Spacer(minLength: Space.s)
            trailing.environment(\.popUpsAreDrawn, true)
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, Space.s + 2)
        .contentShape(Rectangle())
        .settingsMark(title)
    }
}

/// A form row inside a SettingsGroup: a fixed label column, then the field.
public struct LabeledField<Field: View>: View {
    var label: String
    var field: Field

    public init(_ label: String, @ViewBuilder field: () -> Field) {
        self.label = label
        self.field = field()
    }

    public var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.m) {
            Text(label).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).frame(width: textScaled(72), alignment: .leading)
            field.frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, Space.s + 3)
    }
}

/// A hairline divider inset to line up with row text.
/// The confirm button of a sheet.
public struct SheetConfirm {
    var title: String
    var disabled: Bool
    var action: () -> Void

    public init(_ title: String, disabled: Bool = false, action: @escaping () -> Void) {
        self.title = title
        self.disabled = disabled
        self.action = action
    }
}

/// The frame of an editor sheet.
///
/// On iPhone and iPad it is a navigation stack with Cancel and Save in the
/// bar. On the Mac a navigation stack in a sheet draws tinted title and
/// button bars that do not match the app, so there it is a plain panel: a
/// title, the content, and the buttons in a footer.
public struct SheetScaffold<Content: View>: View {
    var title: String
    var size: CGSize
    var cancelTitle: String?
    var onCancel: (() -> Void)?
    var confirm: SheetConfirm?
    var content: Content
    @Environment(\.dismiss) private var dismiss

    public init(_ title: String, size: CGSize = CGSize(width: 520, height: 560), cancelTitle: String? = "Cancel",
                onCancel: (() -> Void)? = nil, confirm: SheetConfirm? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.size = size
        self.cancelTitle = cancelTitle
        self.onCancel = onCancel
        self.confirm = confirm
        self.content = content()
    }

    private func cancel() { if let onCancel { onCancel() } else { dismiss() } }

    public var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack {
                Text(title).font(.acornTitle).foregroundStyle(AcornColor.ink).lineLimit(1)
                Spacer()
            }
            .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
            Divider()
            content
                .scrollContentBackground(.hidden)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            Divider()
            HStack(spacing: 10) {
                Spacer()
                if let cancelTitle {
                    Button(cancelTitle, action: cancel).buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                }
                if let confirm {
                    Button(confirm.title, action: confirm.action).buttonStyle(.acornPrimary(small: true))
                        .keyboardShortcut(.defaultAction).disabled(confirm.disabled)
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 14)
        }
        .background(AcornColor.canvas)
        // Smaller in a small window, or it would hang out of it.
        .macSheetFrame(width: size.width, height: size.height, minWidth: min(size.width, 480), minHeight: min(size.height, 360))
        .onExitCommand(perform: cancel)
        #else
        NavigationStack {
            content
                .navigationTitle(title)
                .toolbar {
                    if let cancelTitle {
                        ToolbarItem(placement: .cancellationAction) { Button(cancelTitle, action: cancel) }
                    }
                    if let confirm {
                        ToolbarItem(placement: .confirmationAction) { Button(confirm.title, action: confirm.action).disabled(confirm.disabled) }
                    }
                }
        }
        #endif
    }
}

/// Long content cut to a height, with a soft end and a button that shows the
/// rest. Content that is only a little taller is shown in full.
public struct FoldedContent<Content: View>: View {
    var limit: CGFloat
    var content: Content
    @State private var height: CGFloat = 0
    @State private var open = false

    public init(limit: CGFloat = 260, @ViewBuilder content: () -> Content) {
        self.limit = limit
        self.content = content()
    }

    private var isLong: Bool { height > limit + 60 }

    private var measured: some View {
        content
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
    }

    public var body: some View {
        let cut = isLong && !open
        VStack(alignment: .leading, spacing: Space.s) {
            // The mask only on long content: text drawn through one is softer.
            if isLong {
                measured
                    .frame(height: cut ? limit : nil, alignment: .top)
                    .clipped()
                    .mask {
                        VStack(spacing: 0) {
                            Color.black
                            LinearGradient(colors: [.black, .black.opacity(cut ? 0 : 1)], startPoint: .top, endPoint: .bottom).frame(height: cut ? 56 : 0)
                        }
                    }
            } else {
                measured
            }
            if isLong {
                Button(open ? "Show Less" : "Show All") { Motion.toggle(opening: !open) { open.toggle() } }
                    .buttonStyle(.plain)
                    .font(.acornCallout.weight(.medium))
                    .foregroundStyle(AcornColor.accent)
            }
        }
    }
}

/// A small answer field with Send, for a reply in place (not the composer).
/// Return sends on the Mac; a failed send keeps the text and says why. Send
/// is in the field, so that the iPhone's keyboard never covers it. Leaving
/// the empty field closes it, and so does Escape.
public struct QuickReplyField: View {
    var prompt: String
    var send: (String) async throws -> Void
    var cancel: () -> Void
    @State private var text = ""
    @State private var sending = false
    @State private var error: AcornError?
    @FocusState private var focused: Bool

    public init(_ prompt: String, send: @escaping (String) async throws -> Void, cancel: @escaping () -> Void) {
        self.prompt = prompt
        self.send = send
        self.cancel = cancel
    }

    private var trimmed: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .bottom, spacing: Space.s) {
                TextField(prompt, text: $text, axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.acornBody)
                    .lineLimit(1...8)
                    .focused($focused)
                    .onSubmit(submit)
                    .disabled(sending)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 5)
                Button(action: submit) {
                    HStack(spacing: 5) {
                        if sending { ProgressView().controlSize(.mini) }
                        Text("Send")
                    }
                }
                .buttonStyle(.acornPrimary(small: true))
                .disabled(trimmed.isEmpty || sending)
            }
            .padding(.leading, 10).padding(.trailing, 5).padding(.vertical, 5)
            .acornSurface(AcornColor.sunken, radius: Radius.m)
            if let error { ErrorMessageView(error) }
        }
        .onChange(of: focused) { was, now in
            if was, !now, trimmed.isEmpty, !sending { cancel() }
        }
        .onAppear { focused = true }
        #if os(macOS)
        .onExitCommand(perform: cancel)
        #endif
    }

    private func submit() {
        let message = trimmed
        guard !message.isEmpty, !sending else { return }
        sending = true
        error = nil
        Task {
            do {
                try await send(message)
                Haptics.success()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            sending = false
        }
    }
}

public struct RowDivider: View {
    var inset: CGFloat
    public init(inset: CGFloat = Space.m) { self.inset = inset }
    public var body: some View {
        Rectangle().fill(AcornColor.hairline).frame(height: 1).padding(.leading, inset)
    }
}

extension Date {
    /// "now", "3m", "2h", "Yesterday", "12 Dec", "12 Dec 2023".
    public var shortRelative: String {
        let s = -timeIntervalSinceNow
        if s < 45 { return "now" }
        if s < 3600 { return "\(max(1, Int(s / 60)))m" }
        if s < 86400 && Calendar.current.isDateInToday(self) { return "\(Int(s / 3600))h" }
        if Calendar.current.isDateInYesterday(self) { return "Yesterday" }
        if s < 6 * 86400 { return formatted(.dateTime.weekday(.abbreviated)) }
        let day = Date.FormatStyle.dateTime.day().month(.abbreviated)
        return formatted(s > 330 * 86400 ? day.year() : day)
    }

    /// "Today", "Yesterday", "Thursday 17 December": the heading of a day.
    public var dayName: String {
        if Calendar.current.isDateInToday(self) { return "Today" }
        if Calendar.current.isDateInYesterday(self) { return "Yesterday" }
        let day = Date.FormatStyle.dateTime.weekday(.wide).day().month(.wide)
        return formatted(Calendar.current.isDate(self, equalTo: .now, toGranularity: .year) ? day : day.year())
    }
}

/// A short relative time ("now", "3m", "2h") that stays correct while it is
/// on screen: it is drawn again at every full minute.
public struct RelativeTime: View {
    let date: Date
    public init(_ date: Date) { self.date = date }
    public var body: some View {
        TimelineView(.everyMinute) { _ in Text(date.shortRelative) }
    }
}

extension Int {
    /// 1234 → "1.2k".
    public var compact: String {
        if self < 1000 { return "\(self)" }
        if self < 999_950 { return String(format: "%.1fk", Double(self) / 1000).replacingOccurrences(of: ".0k", with: "k") }
        // 999,950 and up would read "1000k", 999,950,000 and up "1000M".
        if self < 999_950_000 { return String(format: "%.1fM", Double(self) / 1_000_000).replacingOccurrences(of: ".0M", with: "M") }
        return String(format: "%.1fB", Double(self) / 1_000_000_000).replacingOccurrences(of: ".0B", with: "B")
    }

    /// "1 token", "1.2k tokens".
    var tokens: String { compact + (self == 1 ? " token" : " tokens") }
}

/// A form field for text that runs over several lines. A macOS form puts a
/// field to the right of its label and right-aligns the text, which reads
/// badly over more than one line, so here the label sits above the text.
public struct FormTextArea: View {
    let label: String
    @Binding var text: String
    let prompt: String
    let lines: ClosedRange<Int>

    public init(_ label: String, text: Binding<String>, prompt: String = "", lines: ClosedRange<Int> = 3...8) {
        self.label = label
        self._text = text
        self.prompt = prompt
        self.lines = lines
    }

    public var body: some View {
        #if os(macOS)
        VStack(alignment: .leading, spacing: 6) {
            Text(label)
            TextField(label, text: $text, prompt: Text(prompt), axis: .vertical)
                .labelsHidden()
                .textFieldStyle(.plain)
                .multilineTextAlignment(.leading)
                .lineLimit(lines)
                .foregroundStyle(AcornColor.inkSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .contain)
        #else
        TextField(label, text: $text, prompt: Text(prompt), axis: .vertical).lineLimit(lines)
        #endif
    }
}

/// The top of a page: its name, one line of explanation, and what can be
/// added there. The iPhone shows the name and the button in its own bar.
struct PageHeader<Actions: View>: View {
    var title: String
    var text: String?
    var actions: Actions
    init(_ title: String, _ text: String? = nil, @ViewBuilder actions: () -> Actions) {
        self.title = title
        self.text = text
        self.actions = actions()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if PageMetrics.showsDisplayTitle {
                HStack(alignment: .firstTextBaseline) {
                    Text(title).font(.acornDisplay(26)).accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 12)
                    actions
                }
            }
            if let text {
                // No fixed height here: on a page that doesn't scroll, the text
                // at its narrowest would push the window's contents out of it.
                Text(text).font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                    .contentTransition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

extension PageHeader where Actions == EmptyView {
    init(_ title: String, _ text: String? = nil) { self.init(title, text) { EmptyView() } }
}

/// On a row: a bot made this, not you.
struct MadeByBotMark: View {
    var body: some View {
        Image(systemName: "sparkle").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .help("Made by a bot")
            .accessibilityLabel("Made by a bot")
    }
}

/// A symbol on a softly tinted tile: what a row or a card starts with. 28
/// points in lists and cards, 24 in dense lists, 22 for a tool call.
struct SymbolTile: View {
    var symbol: String
    var tint: Color
    var size: CGFloat
    /// Another ground than the soft tint (plain things stand on grey).
    var ground: Color?
    init(_ symbol: String, tint: Color, size: CGFloat = 28, ground: Color? = nil) {
        self.symbol = symbol
        self.tint = tint
        self.size = size
        self.ground = ground
    }

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.46, weight: .semibold))
            .foregroundStyle(tint)
            .frame(width: textScaled(size), height: textScaled(size))
            .background(ground ?? tint.opacity(0.13), in: RoundedRectangle(cornerRadius: textScaled(size) * 0.27, style: .continuous))
            .accessibilityHidden(true)
    }
}

/// A white symbol on a small tinted tile, as in the iPhone's Settings.
public struct IconTile: View {
    var symbol: String
    var tint: Color
    var size: CGFloat
    public init(symbol: String, tint: Color, size: CGFloat = 30) {
        self.symbol = symbol
        self.tint = tint
        self.size = size
    }
    public var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.5, weight: .semibold))
            .foregroundStyle(AcornColor.onTint)
            .frame(width: textScaled(size), height: textScaled(size))
            .background(tint.gradient, in: RoundedRectangle(cornerRadius: textScaled(size) * 0.27, style: .continuous))
            .accessibilityHidden(true)
    }
}
