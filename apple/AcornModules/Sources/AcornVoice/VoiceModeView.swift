import AcornSpeech
import AcornTangram
import SwiftUI
import UniformTypeIdentifiers

/// Full-screen voice conversation with a bot.
///
/// Shows the bot's avatar reacting to the user's voice and the bot's speech, the live
/// transcript, the state (listening, thinking, speaking) and the controls (mute,
/// end, when the bot answers). On the Mac: Space to talk or to stop the answer, M to mute, Esc to end.
public struct VoiceModeView: View {
    let session: VoiceSession
    let botName: String
    let colors: [Color]
    let seed: Int
    let shape: String?
    let own: TangramOwn?
    let autoStart: Bool
    let onEnd: () -> Void
    /// Freezes all animation at this time (snapshots).
    let frozenTime: Double?

    @Environment(\.openURL) private var openURL
    @FocusState private var focused: Bool
    @State private var picksMemo = false
    /// The real safe area. The content ignores the safe area (for the backdrop), so a reader
    /// inside it sees zero insets and the header would sit under the Dynamic Island.
    @State private var safeArea = EdgeInsets()

    public init(session: VoiceSession, botName: String, colors: [Color], seed: Int, shape: String? = nil, own: TangramOwn? = nil,
                autoStart: Bool = true, onEnd: @escaping () -> Void) {
        self.init(session: session, botName: botName, colors: colors, seed: seed, shape: shape, own: own,
                  autoStart: autoStart, frozenTime: nil, onEnd: onEnd)
    }

    init(session: VoiceSession, botName: String, colors: [Color], seed: Int, shape: String?, own: TangramOwn? = nil,
         autoStart: Bool, frozenTime: Double?, onEnd: @escaping () -> Void) {
        self.session = session
        self.botName = botName
        self.colors = colors.isEmpty ? TangramColor.standard.map(\.color) : colors
        self.seed = seed
        self.shape = shape
        self.own = own
        self.autoStart = autoStart
        self.frozenTime = frozenTime
        self.onEnd = onEnd
    }

    public var body: some View {
        GeometryReader { geo in
            let layout = Layout(size: geo.size, safeTop: max(geo.safeAreaInsets.top, safeArea.top),
                                safeBottom: max(geo.safeAreaInsets.bottom, safeArea.bottom),
                                pushToTalk: session.inputMode == .pushToTalk && session.error == nil,
                                hasError: session.error != nil)
            ZStack {
                VoiceBackdrop(colors: colors, frozenTime: frozenTime)

                VStack(spacing: 0) {
                    header
                        .frame(height: Layout.header)
                        .padding(.top, layout.top)
                    // The avatar takes the height that is left and gives it up
                    // first: the header, the error and the controls keep
                    // their own height and are never pushed out of the window.
                    avatar(maxSize: layout.avatar)
                        .frame(maxHeight: .infinity)
                        .layoutPriority(-1)
                    // Nothing to show while an error is up: no empty gap.
                    transcript
                        .frame(maxWidth: 620)
                        .frame(height: session.error == nil ? layout.transcript : 0, alignment: .top)
                        .clipped()
                        .padding(.horizontal, 28)
                    if let error = session.error {
                        ErrorCard(error: error, retry: retry, openSettings: { url in openURL(url) })
                            .frame(maxWidth: 520)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.horizontal, 24)
                            .padding(.bottom, 12)
                            // Rises 10 points. `.move(edge: .bottom)` slid it its
                            // whole height up over the controls.
                            .transition(.opacity.combined(with: .offset(y: 10)))
                    }
                    controls
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 8)
                        .padding(.bottom, layout.bottom)
                }
                .frame(maxWidth: .infinity)
            }
        }
        .ignoresSafeArea()
        .overlay(alignment: .topLeading) { deviceMenu }
        // Level with the name: at the bottom it would sit on the error card.
        .overlay(alignment: .topTrailing) { memoButton }
        .fileImporter(isPresented: $picksMemo, allowedContentTypes: [.audio]) { result in
            if case .success(let url) = result { Task { await session.send(voiceMemo: url) } }
        }
        .background {
            GeometryReader { g in
                Color.clear
                    .onAppear { safeArea = g.safeAreaInsets }
                    .onChange(of: g.safeAreaInsets) { _, insets in safeArea = insets }
            }
        }
        .preferredColorScheme(.dark)
        .animation(frozenTime == nil ? .smooth(duration: 0.35) : nil, value: session.state)
        .animation(frozenTime == nil ? .smooth(duration: 0.35) : nil, value: session.error)
        .animation(frozenTime == nil ? .smooth(duration: 0.5) : nil, value: atRest)
        #if os(macOS)
        .focusable()
        .focusEffectDisabled()
        .focused($focused)
        .onKeyPress(.space, phases: [.down, .up]) { press in
            if press.phase == .down { session.beginTalking() } else { session.endTalking() }
            return .handled
        }
        .onKeyPress(.escape) { end(); return .handled }
        .onKeyPress("m") { session.toggleMute(); return .handled }
        .onAppear { focused = true }
        #endif
        .task {
            if autoStart && !session.isActive && session.error == nil { await session.start() }
        }
        .onDisappear { session.stop() }
        .onChange(of: session.endedOutside) { _, ended in if ended { onEnd() } }
    }

    // MARK: Parts

    /// The microphone and the speaker, also while the call runs.
    private var deviceMenu: some View {
        AudioDeviceMenu(devices: session.devices) {
            CornerToolFace(systemImage: "airpods.gen3")
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .padding(.leading, 20)
        .padding(.top, 16)
    }

    /// Sends a recorded voice memo (a sound file) instead of speaking live.
    private var memoButton: some View {
        Button { picksMemo = true } label: {
            CornerToolFace(systemImage: session.isSendingMemo ? "ellipsis" : "waveform.badge.plus")
        }
        .buttonStyle(.plain)
        .disabled(session.isSendingMemo)
        .help("Send a voice memo")
        .accessibilityLabel("Send a voice memo")
        .accessibilityIdentifier("voice.memo")
        .padding(.trailing, 20)
        .padding(.top, 16)
    }

    private var header: some View {
        VStack(spacing: 10) {
            Text(botName)
                .font(.system(size: 22, weight: .semibold, design: .rounded))
                .foregroundStyle(.white)
            StatusPill(text: statusText, color: statusColor,
                       pulsing: session.state == .listening && !session.isMuted && !session.isOnHold && !atRest && frozenTime == nil)
        }
        .accessibilityElement(children: .combine)
    }

    private func avatar(maxSize: CGFloat) -> some View {
        let level = session.state == .speaking ? session.outputLevel : (session.isMuted ? 0 : session.inputLevel)
        return TangramView(look: TangramLook(shape: shape, colors: colors, seed: seed, own: own), state: figure, level: level,
                           motion: frozenTime == nil ? .lively : .still)
            .aspectRatio(1, contentMode: .fit)
            .frame(maxWidth: maxSize, maxHeight: maxSize)
            .saturation(session.isMuted || session.isOnHold || session.state == .idle ? 0.35 : atRest ? 0.6 : 1)
            .opacity(session.state == .preparing || atRest ? 0.75 : 1)
            .contentShape(Circle().scale(0.7))
            .onTapGesture { session.interrupt() }
            .accessibilityLabel("\(botName), \(statusText)")
            .accessibilityHint(session.state == .speaking ? "Double tap to stop the answer." : "")
            .accessibilityAddTraits(.isButton)
    }

    @ViewBuilder
    private var transcript: some View {
        VStack(spacing: 14) {
            switch session.state {
            case _ where session.isOnHold:
                Text("This call goes on when your other call ends.")
                    .font(.system(size: 17, weight: .regular, design: .rounded))
                    .foregroundStyle(.white.opacity(0.6))
                    .multilineTextAlignment(.center)
                Button("Continue Now") { session.resume() }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
                    .accessibilityHint("Puts your other call on hold.")
                    .accessibilityIdentifier("voice.resume")
            case .speaking:
                if let last = session.turns.last(where: { $0.role == .user }) {
                    userLine(last.text, dim: true)
                }
                Text(session.replyText)
                    .font(.system(size: 22, weight: .medium, design: .rounded))
                    .foregroundStyle(.white)
                    .lineLimit(4)
                    .truncationMode(.head)
                    .multilineTextAlignment(.center)
                    .lineSpacing(3)
            case .thinking:
                if let last = session.turns.last(where: { $0.role == .user }) {
                    userLine(last.text, dim: false)
                }
                if !session.replyText.isEmpty {
                    Text(session.replyText)
                        .font(.system(size: 24, weight: .medium, design: .rounded))
                        .foregroundStyle(.white.opacity(0.9))
                        .lineLimit(3)
                        .truncationMode(.head)
                        .multilineTextAlignment(.center)
                } else if let activity = session.statusDetail {
                    activityLine(activity)
                }
            case .listening:
                if !session.partialTranscript.isEmpty {
                    // What it only overhears stays small.
                    userLine(session.partialTranscript, dim: false, large: !atRest)
                } else if let activity = session.statusDetail {
                    activityLine(activity)
                } else {
                    Text(listeningHint)
                        .font(.system(size: 17, weight: .regular, design: .rounded))
                        .foregroundStyle(.white.opacity(0.45))
                        .multilineTextAlignment(.center)
                }
            case .preparing:
                Text(session.statusDetail ?? String(localized: "Getting ready…"))
                    .font(.system(size: 17, weight: .regular, design: .rounded))
                    .foregroundStyle(.white.opacity(0.55))
                    .contentTransition(.numericText())
            case .idle:
                if session.error == nil, let last = session.turns.last {
                    Text(last.text)
                        .font(.system(size: 20, weight: .regular, design: .rounded))
                        .foregroundStyle(.white.opacity(0.6))
                        .lineLimit(3)
                        .truncationMode(.head)
                        .multilineTextAlignment(.center)
                }
            }
            if session.error == nil {
                if let notice = session.devices.notice ?? session.notice { note(notice).accessibilityIdentifier("voice.notice") }
                if let problem = session.memoProblem {
                    note(problem).onTapGesture { session.memoProblem = nil }.accessibilityIdentifier("voice.memoError")
                }
            }
        }
        .frame(maxWidth: .infinity)
    }

    private func note(_ text: String) -> some View {
        Text(text)
            #if os(macOS)
            .font(.system(size: 11))
            #else
            .font(.footnote)
            #endif
            .foregroundStyle(.white.opacity(0.6))
            .multilineTextAlignment(.center)
    }

    /// What the bot is doing (a tool), while it works on an answer.
    private func activityLine(_ activity: String) -> some View {
        Text(activity)
            .font(.system(size: 15, weight: .regular, design: .rounded))
            .foregroundStyle(.white.opacity(0.5))
            .lineLimit(1)
            .truncationMode(.middle)
            .contentTransition(.opacity)
            .accessibilityIdentifier("voice.activity")
    }

    private func userLine(_ text: String, dim: Bool, large: Bool = false) -> some View {
        Text(text)
            .font(.system(size: large ? 24 : 17, weight: .regular, design: .rounded))
            .foregroundStyle(.white.opacity(dim ? 0.42 : (large ? 0.85 : 0.6)))
            .lineLimit(large ? 4 : 2)
            .truncationMode(.head)
            .multilineTextAlignment(.center)
    }

    private var controls: some View {
        VStack(spacing: 18) {
            if session.inputMode == .pushToTalk && session.error == nil {
                HoldToTalkButton(isHeld: session.isTalking, tint: colors[0],
                                 onPress: { session.beginTalking() },
                                 onRelease: { session.endTalking() })
            }
            HStack(spacing: 30) {
                RoundControl(systemImage: session.isMuted ? "mic.slash.fill" : "mic.fill",
                             label: session.isMuted ? String(localized: "Unmute") : String(localized: "Mute"),
                             active: session.isMuted) { session.toggleMute() }
                RoundControl(systemImage: "xmark", label: String(localized: "End"), size: 72, destructive: true) { end() }
                modeMenu
            }
            #if os(macOS)
            Text(session.inputMode.keyHints)
                .font(.system(size: 12, weight: .regular, design: .rounded))
                .foregroundStyle(.white.opacity(0.32))
            #endif
        }
    }

    /// When the bot answers.
    private var modeMenu: some View {
        Menu {
            Picker("When \(botName) answers", selection: Binding(get: { session.inputMode }, set: { session.setInputMode($0) })) {
                ForEach(VoiceSession.InputMode.allCases, id: \.self) { m in
                    Label(m.title(botName), systemImage: m.icon).tag(m)
                }
            }
            .pickerStyle(.inline)
        } label: {
            RoundControlFace(systemImage: session.inputMode.icon, active: session.inputMode != .handsFree)
                .contentTransition(.symbolEffect(.replace))
        }
        .menuStyle(.button)
        .menuIndicator(.hidden)
        .buttonStyle(PressScaleStyle())
        .accessibilityLabel("When \(botName) answers")
        .accessibilityValue(session.inputMode.title(botName))
        .accessibilityIdentifier("voice.mode")
        .help(session.inputMode.title(botName))
    }

    /// Gives the avatar all the height the other parts don't need.
    struct Layout {
        static let header: CGFloat = 76
        var top: CGFloat
        var bottom: CGFloat
        var transcript: CGFloat
        var avatar: CGFloat

        init(size: CGSize, safeTop: CGFloat, safeBottom: CGFloat, pushToTalk: Bool, hasError: Bool) {
            top = max(24, safeTop + 12)
            bottom = max(24, safeBottom + 14)
            transcript = min(176, max(96, size.height * 0.2))
            #if os(macOS)
            let hint: CGFloat = 32
            #else
            let hint: CGFloat = 0
            #endif
            let controls: CGFloat = 8 + 72 + hint + (pushToTalk ? 74 : 0)
            let error: CGFloat = hasError ? 176 : 0
            let free = size.height - top - Self.header - transcript - controls - error - bottom
            avatar = max(110, min(free * 0.86, size.width * 0.72, 420))
        }
    }

    // MARK: Text

    /// Only by name, and nobody has called: the bot hears, but it stays out of the talk.
    private var atRest: Bool {
        session.inputMode == .nameOnly && !session.inConversation && session.state == .listening
    }

    private var figure: TangramState {
        if atRest || session.isOnHold { return .idle }
        switch session.state {
        case .idle, .preparing: return .idle
        case .listening: return .listening
        case .thinking: return .thinking
        case .speaking: return .speaking
        }
    }

    private var statusText: String {
        if session.isOnHold { return String(localized: "On hold") }
        if session.isMuted && session.state == .listening { return String(localized: "Muted") }
        switch session.state {
        case .idle: return session.error == nil ? String(localized: "Ended") : String(localized: "Stopped")
        case .preparing: return String(localized: "Getting ready")
        case .listening:
            if session.isTalking { return String(localized: "Listening") }
            switch session.inputMode {
            case .handsFree: return String(localized: "Listening")
            case .nameOnly: return atRest ? String(localized: "Only by name") : String(localized: "Listening")
            case .pushToTalk: return String(localized: "Ready")
            }
        case .thinking: return String(localized: "Thinking")
        case .speaking: return String(localized: "Speaking")
        }
    }

    private var statusColor: Color {
        if session.isMuted || session.isOnHold { return .orange }
        if atRest { return .white.opacity(0.5) }
        switch session.state {
        case .listening: return Color(red: 0.36, green: 0.9, blue: 0.6)
        case .thinking: return colors[1]
        case .speaking: return colors[0]
        default: return .white.opacity(0.5)
        }
    }

    private var listeningHint: String {
        if session.isMuted { return String(localized: "You're muted.") }
        if session.inputMode == .pushToTalk {
            #if os(macOS)
            return String(localized: "Hold Space or the button while you talk.")
            #else
            return String(localized: "Hold the button while you talk.")
            #endif
        }
        if atRest { return session.nameEachTime ? String(localized: "Say “\(botName)” each time you want an answer.") : String(localized: "Say “\(botName)” to start talking.") }
        return session.inputMode == .nameOnly ? String(localized: "Go ahead, no name needed.") : String(localized: "Go ahead, I'm listening.")
    }

    private func end() {
        session.stop()
        onEnd()
    }

    private func retry() {
        session.dismissError()
        Task { await session.start() }
    }
}

// MARK: - Pieces

struct VoiceBackdrop: View {
    let colors: [Color]
    let frozenTime: Double?

    var body: some View {
        if let frozenTime {
            canvas(time: frozenTime)
        } else {
            TimelineView(.animation(minimumInterval: 1 / 20)) { ctx in
                canvas(time: ctx.date.timeIntervalSinceReferenceDate)
            }
        }
    }

    private func canvas(time: Double) -> some View {
        Canvas { ctx, size in
            ctx.fill(Path(CGRect(origin: .zero, size: size)), with: .color(Color(red: 0.035, green: 0.035, blue: 0.05)))
            ctx.drawLayer { layer in
                layer.addFilter(.blur(radius: max(size.width, size.height) * 0.12))
                let spots: [(Double, Double, Double, Int)] = [(0.2, 0.15, 0.55, 0), (0.85, 0.35, 0.5, 1), (0.45, 0.95, 0.6, 2)]
                for (x, y, r, i) in spots {
                    let dx = 0.04 * sin(time * 0.07 + Double(i) * 2)
                    let dy = 0.03 * cos(time * 0.05 + Double(i))
                    let c = CGPoint(x: (x + dx) * size.width, y: (y + dy) * size.height)
                    let radius = r * max(size.width, size.height) * 0.5
                    layer.fill(Path(ellipseIn: CGRect(x: c.x - radius, y: c.y - radius, width: radius * 2, height: radius * 2)),
                               with: .color(colors[i % colors.count].opacity(0.16)))
                }
            }
            // Vignette.
            let center = CGPoint(x: size.width / 2, y: size.height / 2)
            ctx.fill(Path(CGRect(origin: .zero, size: size)), with: .radialGradient(
                Gradient(colors: [.clear, .black.opacity(0.45)]), center: center,
                startRadius: min(size.width, size.height) * 0.3, endRadius: max(size.width, size.height) * 0.75))
        }
        .ignoresSafeArea()
    }
}

struct StatusPill: View {
    let text: String
    let color: Color
    let pulsing: Bool

    var body: some View {
        HStack(spacing: 8) {
            // Driven by the clock: a repeating SwiftUI animation started in
            // onAppear also repeats every layout change of that moment.
            TimelineView(.animation(minimumInterval: 1 / 30, paused: !pulsing)) { ctx in
                let wave = pulsing ? (1 - cos(ctx.date.timeIntervalSinceReferenceDate / 0.9 * .pi)) / 2 : 0
                Circle()
                    .fill(color)
                    .frame(width: 8, height: 8)
                    .shadow(color: color.opacity(0.8), radius: 4)
                    .scaleEffect(1 + 0.25 * wave)
                    .opacity(1 - 0.3 * wave)
            }
            .frame(width: 8, height: 8)
            Text(text)
                .font(.system(size: 14, weight: .medium, design: .rounded))
                .foregroundStyle(.white.opacity(0.8))
                .contentTransition(.opacity)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 7)
        .background(Capsule().fill(.white.opacity(0.08)))
        .overlay(Capsule().strokeBorder(.white.opacity(0.1), lineWidth: 1))
    }
}

extension VoiceSession.InputMode {
    func title(_ bot: String) -> String {
        switch self {
        case .handsFree: String(localized: "Always")
        case .nameOnly: String(localized: "Only when I say “\(bot)”")
        case .pushToTalk: String(localized: "Push to talk")
        }
    }

    var icon: String {
        switch self {
        case .handsFree: "waveform"
        case .nameOnly: "ear.fill"
        case .pushToTalk: "hand.tap.fill"
        }
    }

    /// What the keys do on the Mac; for Space see `VoiceSession.beginTalking`.
    var keyHints: String {
        self == .pushToTalk ? String(localized: "Hold Space to talk · M to mute · Esc to end") : String(localized: "Space stops the answer · M to mute · Esc to end")
    }
}

/// A small tool in a corner of the call, for a button or a menu.
struct CornerToolFace: View {
    let systemImage: String

    var body: some View {
        Image(systemName: systemImage)
            .font(.system(size: 17, weight: .medium))
            .foregroundStyle(.white.opacity(0.85))
            .frame(width: 44, height: 44)
            .background(.white.opacity(0.12), in: Circle())
            .contentShape(Circle())
    }
}

/// The look of a round control, for a button or a menu.
struct RoundControlFace: View {
    let systemImage: String
    var size: CGFloat = 60
    var active = false
    var destructive = false

    var body: some View {
        ZStack {
            Circle()
                .fill(destructive ? AnyShapeStyle(Color(red: 1, green: 0.27, blue: 0.3))
                                  : AnyShapeStyle(Color.white.opacity(active ? 0.92 : 0.1)))
            Circle()
                .strokeBorder(.white.opacity(destructive ? 0.25 : 0.14), lineWidth: 1)
            Image(systemName: systemImage)
                .font(.system(size: size * 0.36, weight: .semibold))
                .foregroundStyle(active && !destructive ? Color.black.opacity(0.85) : .white)
        }
        .frame(width: size, height: size)
        .shadow(color: destructive ? Color.red.opacity(0.35) : .clear, radius: 14, y: 4)
        .contentShape(Circle())
    }
}

struct RoundControl: View {
    let systemImage: String
    let label: String
    var size: CGFloat = 60
    var active = false
    var destructive = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            RoundControlFace(systemImage: systemImage, size: size, active: active, destructive: destructive)
        }
        .buttonStyle(PressScaleStyle())
        .accessibilityLabel(label)
        .help(label)
    }
}

struct PressScaleStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            // Felt, not seen: 0.92 visibly collapsed the button.
            .scaleEffect(configuration.isPressed ? 0.97 : 1)
            .animation(.spring(duration: 0.25), value: configuration.isPressed)
    }
}

struct HoldToTalkButton: View {
    let isHeld: Bool
    let tint: Color
    let onPress: () -> Void
    let onRelease: () -> Void
    @State private var pressing = false

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: isHeld ? "waveform" : "mic.fill")
                .font(.system(size: 17, weight: .semibold))
            Text(isHeld ? "Release to send" : "Hold to talk")
                .font(.system(size: 17, weight: .semibold, design: .rounded))
        }
        .foregroundStyle(isHeld ? Color.black.opacity(0.85) : .white)
        .padding(.horizontal, 28)
        .frame(height: 56)
        .background(Capsule().fill(isHeld ? AnyShapeStyle(tint) : AnyShapeStyle(Color.white.opacity(0.12))))
        .overlay(Capsule().strokeBorder(.white.opacity(0.16), lineWidth: 1))
        .scaleEffect(isHeld ? 1.04 : 1)
        .animation(.spring(duration: 0.25), value: isHeld)
        .gesture(
            DragGesture(minimumDistance: 0)
                .onChanged { _ in
                    if !pressing { pressing = true; onPress() }
                }
                .onEnded { _ in
                    pressing = false
                    onRelease()
                }
        )
        .accessibilityLabel("Hold to talk")
        .accessibilityAddTraits(.isButton)
        .accessibilityAction(named: isHeld ? "Send" : "Start talking") { isHeld ? onRelease() : onPress() }
    }
}

struct ErrorCard: View {
    let error: VoiceError
    let retry: () -> Void
    let openSettings: (URL) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(Color(red: 1, green: 0.75, blue: 0.3))
                Text(error.errorDescription ?? String(localized: "Something went wrong."))
                    .font(.system(size: 16, weight: .semibold, design: .rounded))
                    .foregroundStyle(.white)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let hint = error.recoverySuggestion {
                Text(hint)
                    .font(.system(size: 14, design: .rounded))
                    .foregroundStyle(.white.opacity(0.7))
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 10) {
                if let url = error.settingsURL, let title = error.settingsButtonTitle {
                    Button(title) { openSettings(url) }
                        .buttonStyle(CapsuleButtonStyle(prominent: true))
                }
                Button("Try Again", action: retry)
                    .buttonStyle(CapsuleButtonStyle(prominent: error.settingsURL == nil))
            }
            .padding(.top, 2)
        }
        .padding(16)
        .frame(maxWidth: 520, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 20, style: .continuous).fill(.white.opacity(0.08)))
        .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(.white.opacity(0.12), lineWidth: 1))
    }
}

struct CapsuleButtonStyle: ButtonStyle {
    let prominent: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 14, weight: .semibold, design: .rounded))
            .foregroundStyle(prominent ? Color.black.opacity(0.85) : .white)
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
            .background(Capsule().fill(prominent ? AnyShapeStyle(Color.white) : AnyShapeStyle(Color.white.opacity(0.12))))
            .opacity(configuration.isPressed ? 0.8 : 1)
    }
}
