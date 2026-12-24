#if os(macOS)
import AcornBlob
import AcornTangram
import AppKit
import SwiftUI

/// Window numbers of our overlay windows, kept out of screenshots.
@MainActor
enum OverlayWindows {
    static var ids: Set<CGWindowID> = []
}

/// The on-screen indicator while a bot uses the Mac: a floating, non-activating panel at
/// the top of the main screen ("Nova is using your Mac", last action, Stop) and a soft
/// glow around the edges of every screen. Both are excluded from bot screenshots.
@MainActor
final class ComputerIndicator {
    private weak var safety: ComputerSafety?
    private var panel: NSPanel?
    private var glowWindows: [NSWindow] = []
    private var screenObserver: NSObjectProtocol?

    init(safety: ComputerSafety) {
        self.safety = safety
    }

    func show() {
        guard let safety else { return }
        if panel == nil { makePanel(safety) }
        if glowWindows.isEmpty { makeGlowWindows(safety) }
        positionPanel()
        panel?.orderFrontRegardless()
        for w in glowWindows { w.orderFrontRegardless() }
        if screenObserver == nil {
            screenObserver = NotificationCenter.default.addObserver(
                forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.rebuildGlow() }
            }
        }
    }

    func hide() {
        panel?.orderOut(nil)
        for w in glowWindows { w.orderOut(nil) }
    }

    func refreshLayout() {
        positionPanel()
    }

    private func makePanel(_ safety: ComputerSafety) {
        let panel = IndicatorPanel(contentRect: NSRect(x: 0, y: 0, width: 420, height: 84),
                                   styleMask: [.nonactivatingPanel, .borderless, .fullSizeContentView],
                                   backing: .buffered, defer: false)
        panel.isFloatingPanel = true
        panel.level = .statusBar
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.hasShadow = false
        panel.hidesOnDeactivate = false
        panel.isMovableByWindowBackground = true
        panel.becomesKeyOnlyIfNeeded = true
        panel.sharingType = .none
        let host = NSHostingView(rootView: ComputerOverlayView(safety: safety, onStop: { [weak safety] in safety?.stopAll() }))
        host.sizingOptions = [.intrinsicContentSize]
        panel.contentView = host
        self.panel = panel
        OverlayWindows.ids.insert(CGWindowID(panel.windowNumber))
    }

    private func positionPanel() {
        guard let panel, let screen = NSScreen.main ?? NSScreen.screens.first else { return }
        let size = panel.contentView?.fittingSize ?? NSSize(width: 420, height: 84)
        let visible = screen.visibleFrame
        let origin = NSPoint(x: visible.midX - size.width / 2, y: visible.maxY - size.height - 10)
        panel.setFrame(NSRect(origin: origin, size: size), display: true)
    }

    private func makeGlowWindows(_ safety: ComputerSafety) {
        for screen in NSScreen.screens {
            let w = NSWindow(contentRect: screen.frame, styleMask: [.borderless], backing: .buffered, defer: false)
            w.setFrame(screen.frame, display: false)
            w.level = NSWindow.Level(rawValue: Int(CGWindowLevelForKey(.overlayWindow)))
            w.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
            w.backgroundColor = .clear
            w.isOpaque = false
            w.hasShadow = false
            w.ignoresMouseEvents = true
            w.sharingType = .none
            w.contentView = NSHostingView(rootView: ScreenGlowView(safety: safety))
            glowWindows.append(w)
            OverlayWindows.ids.insert(CGWindowID(w.windowNumber))
        }
    }

    private func rebuildGlow() {
        guard let safety else { return }
        let visible = glowWindows.first?.isVisible ?? false
        for w in glowWindows {
            OverlayWindows.ids.remove(CGWindowID(w.windowNumber))
            w.orderOut(nil)
        }
        glowWindows = []
        if visible {
            makeGlowWindows(safety)
            for w in glowWindows { w.orderFrontRegardless() }
            positionPanel()
        }
    }
}

private final class IndicatorPanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

// MARK: - Views

/// The floating "<bot> is using your Mac" card.
public struct ComputerOverlayView: View {
    let safety: ComputerSafety
    let onStop: () -> Void
    let frozenTime: Double?

    public init(safety: ComputerSafety, onStop: @escaping () -> Void) {
        self.init(safety: safety, frozenTime: nil, onStop: onStop)
    }

    init(safety: ComputerSafety, frozenTime: Double?, onStop: @escaping () -> Void) {
        self.safety = safety
        self.frozenTime = frozenTime
        self.onStop = onStop
    }

    private var bot: ComputerBotAppearance {
        safety.activeBot ?? ComputerBotAppearance(name: "A bot", colors: [], seed: 1)
    }

    private var colors: [Color] { OverlayPalette.colors(bot.colors) }

    public var body: some View {
        let stopped = safety.isStopped
        HStack(spacing: 14) {
            TangramView(look: TangramLook(shape: bot.shape, colors: colors, seed: bot.seed),
                        state: stopped ? .asleep : (safety.runningCount > 0 ? .computer : .idle),
                        motion: frozenTime == nil ? .calm : .still)
                .frame(width: 50, height: 50)
                .saturation(stopped ? 0.2 : 1)

            VStack(alignment: .leading, spacing: 3) {
                Group {
                    if stopped {
                        Text("\(Text("Stopped.").fontWeight(.semibold)) \(bot.name) can't use your Mac.")
                    } else {
                        Text("\(Text(bot.name).fontWeight(.semibold)) is using your Mac")
                    }
                }
                .font(.system(size: 13.5, design: .rounded))
                .foregroundStyle(.white)
                .lineLimit(1)

                if let entry = safety.lastEntry, !stopped {
                    HStack(spacing: 6) {
                        Image(systemName: entry.symbol)
                            .font(.system(size: 10.5, weight: .semibold))
                            .foregroundStyle(colors[0])
                            .frame(width: textScaled(14))
                        Text(entry.summary)
                            .font(.system(size: 12, design: .rounded))
                            .foregroundStyle(.white.opacity(0.68))
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if case .failed = entry.outcome {
                            Image(systemName: "exclamationmark.circle.fill")
                                .font(.system(size: 10.5))
                                .foregroundStyle(.orange)
                        }
                    }
                } else if stopped {
                    Text("Its turn was cancelled. Ask again when you're ready.")
                        .font(.system(size: 12, design: .rounded))
                        .foregroundStyle(.white.opacity(0.55))
                }
            }
            .frame(width: textScaled(stopped ? 300 : 236), alignment: .leading)

            if !stopped {
                VStack(spacing: 4) {
                    Button(action: onStop) {
                        HStack(spacing: 5) {
                            Image(systemName: "stop.fill").font(.system(size: 9.5, weight: .bold))
                            Text("Stop").font(.system(size: 13, weight: .semibold, design: .rounded))
                        }
                        .foregroundStyle(.white)
                        .padding(.horizontal, 13)
                        .frame(height: textScaled(28))
                        .background(Capsule().fill(Color(red: 1, green: 0.27, blue: 0.3)))
                        .overlay(Capsule().strokeBorder(.white.opacity(0.22), lineWidth: 1))
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Stop \(bot.name) from using your Mac")
                    .help("Stop now (or hold Esc for one second)")

                    EscHint(progress: safety.escapeHoldProgress)
                }
            }
        }
        .padding(.leading, 14)
        .padding(.trailing, 16)
        .padding(.vertical, 12)
        .background(
            ZStack {
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .fill(Color(red: 0.07, green: 0.07, blue: 0.09).opacity(0.94))
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .fill(LinearGradient(colors: [colors[0].opacity(0.22), colors[1].opacity(0.05), .clear],
                                         startPoint: .leading, endPoint: .trailing))
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .strokeBorder(LinearGradient(colors: [colors[0].opacity(0.7), colors[1].opacity(0.35), colors[2].opacity(0.5)],
                                                 startPoint: .topLeading, endPoint: .bottomTrailing), lineWidth: 1)
            }
            .shadow(color: .black.opacity(0.35), radius: 18, y: 8)
            .shadow(color: colors[0].opacity(0.25), radius: 24)
        )
        .padding(24) // room for the shadow inside the panel
        .environment(\.colorScheme, .dark)
        .accessibilityElement(children: .contain)
    }
}

private struct EscHint: View {
    let progress: Double

    var body: some View {
        ZStack(alignment: .leading) {
            Capsule().fill(.white.opacity(0.08))
            Capsule().fill(Color(red: 1, green: 0.27, blue: 0.3).opacity(0.75))
                .frame(width: textScaled(46) * progress)
            Text("hold esc")
                .font(.system(size: 9, weight: .medium, design: .rounded))
                .foregroundStyle(.white.opacity(progress > 0 ? 0.9 : 0.5))
                .frame(maxWidth: .infinity)
        }
        .frame(width: textScaled(46), height: textScaled(13))
        .clipShape(Capsule())
        .accessibilityHidden(true)
    }
}

/// A soft glowing border around a whole screen in the bot's colors.
public struct ScreenGlowView: View {
    let safety: ComputerSafety
    let frozenTime: Double?

    public init(safety: ComputerSafety) {
        self.safety = safety
        self.frozenTime = nil
    }

    init(safety: ComputerSafety, frozenTime: Double?) {
        self.safety = safety
        self.frozenTime = frozenTime
    }

    public var body: some View {
        let colors = OverlayPalette.colors(safety.activeBot?.colors ?? [])
        let stopped = safety.isStopped
        Group {
            if let frozenTime {
                GlowBorder(colors: colors, time: frozenTime, stopped: stopped)
            } else {
                TimelineView(.animation(minimumInterval: 1 / 30)) { ctx in
                    GlowBorder(colors: colors, time: ctx.date.timeIntervalSinceReferenceDate, stopped: stopped)
                }
            }
        }
        .ignoresSafeArea()
        .allowsHitTesting(false)
    }
}

private struct GlowBorder: View {
    let colors: [Color]
    let time: Double
    let stopped: Bool

    var body: some View {
        let angle = Angle.degrees((time * 24).truncatingRemainder(dividingBy: 360))
        let breathe = 0.72 + 0.28 * sin(time * 1.6)
        let gradient = AngularGradient(colors: colors + [colors[0]], center: .center, angle: angle)
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        ZStack {
            shape.strokeBorder(gradient, lineWidth: 14).blur(radius: 18).opacity(0.75 * breathe)
            shape.strokeBorder(gradient, lineWidth: 5).blur(radius: 5).opacity(0.85 * breathe)
            shape.strokeBorder(gradient, lineWidth: 1.5).opacity(0.9)
        }
        .saturation(stopped ? 0 : 1)
        .opacity(stopped ? 0.5 : 1)
    }
}

enum OverlayPalette {
    static func colors(_ input: [Color]) -> [Color] {
        let base = input.isEmpty ? [Color(hex: "#7C5CFF")!, Color(hex: "#FF6FB5")!, Color(hex: "#FFB347")!] : input
        return (0..<3).map { base[$0 % base.count] }
    }
}

// MARK: - Snapshots

public extension ComputerSafety {
    /// A safety object showing a bot mid-action, for previews and snapshots. Never acts.
    static func preview(bot: ComputerBotAppearance, lastAction: ComputerAction, params: [String: JSONValue],
                        running: Bool = false, stopped: Bool = false, escapeProgress: Double = 0) -> ComputerSafety {
        let s = ComputerSafety(isEnabled: true)
        s.showsIndicator = false
        s.applyPreview(bot: bot, lastAction: lastAction, params: params, running: running, stopped: stopped, escapeProgress: escapeProgress)
        return s
    }
}

public extension ComputerOverlayView {
    static func snapshot(safety: ComputerSafety, time: Double = 4.2) -> ComputerOverlayView {
        ComputerOverlayView(safety: safety, frozenTime: time, onStop: {})
    }
}

public extension ScreenGlowView {
    static func snapshot(safety: ComputerSafety, time: Double = 4.2) -> ScreenGlowView {
        ScreenGlowView(safety: safety, frozenTime: time)
    }
}

#endif
