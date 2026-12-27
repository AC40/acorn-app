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
    private(set) var glowWindows: [NSWindow] = []
    private var screenObserver: NSObjectProtocol?

    init(safety: ComputerSafety) {
        self.safety = safety
    }

    func show() {
        guard let safety else { return }
        if panel == nil { makePanel(safety) }
        if glowWindows.isEmpty { makeGlowWindows(safety) }
        if panel?.isVisible == true { fit() } else { place() }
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
        removeGlow()
    }

    /// The glow goes and is not only hidden: SwiftUI plays on in a window that nobody sees.
    private func removeGlow() {
        for w in glowWindows {
            OverlayWindows.ids.remove(CGWindowID(w.windowNumber))
            w.orderOut(nil)
            w.contentView = nil
        }
        glowWindows = []
    }

    /// Follows the size of the card. The panel stays where it is: the user may have moved it.
    func fit() {
        guard let panel else { return }
        layOut(top: NSPoint(x: panel.frame.midX, y: panel.frame.maxY))
    }

    /// At the top of the main screen.
    private func place() {
        guard let visible = (NSScreen.main ?? NSScreen.screens.first)?.visibleFrame else { return }
        layOut(top: NSPoint(x: visible.midX, y: visible.maxY - 10))
    }

    private func layOut(top: NSPoint) {
        guard let panel, let size = panel.contentView?.fittingSize else { return }
        panel.setFrame(NSRect(x: top.x - size.width / 2, y: top.y - size.height, width: size.width, height: size.height), display: true)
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

    func makeGlowWindows(_ safety: ComputerSafety) {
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
        let visible = !glowWindows.isEmpty
        removeGlow()
        if visible {
            makeGlowWindows(safety)
            for w in glowWindows { w.orderFrontRegardless() }
            place()
        }
    }
}

private final class IndicatorPanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

// MARK: - Views

/// The floating "<bot> is using your Mac" card.
struct ComputerOverlayView: View {
    let safety: ComputerSafety
    /// Nothing moves: for pictures.
    var isStill = false
    let onStop: () -> Void

    private var bot: ComputerBotAppearance {
        safety.activeBot ?? ComputerBotAppearance(name: String(localized: "A bot"), colors: [], seed: 1)
    }

    private var colors: [Color] { OverlayPalette.colors(bot.colors) }

    var body: some View {
        let stopped = safety.isStopped
        HStack(spacing: 14) {
            TangramView(look: TangramLook(shape: bot.shape, colors: colors, seed: bot.seed, own: bot.own),
                        state: stopped ? .asleep : (safety.runningCount > 0 ? .computer : .idle),
                        motion: isStill ? .still : .calm)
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
struct ScreenGlowView: View {
    let safety: ComputerSafety
    /// One moment of the animation: for pictures.
    var frozenTime: Double?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let colors = OverlayPalette.colors(safety.activeBot?.colors ?? [])
        let stopped = safety.isStopped
        Group {
            if let time = frozenTime ?? (reduceMotion ? 0 : nil) {
                GlowBorder(colors: colors, time: time, stopped: stopped)
            } else {
                MovingGlow(colors: colors, stopped: stopped)
            }
        }
        .ignoresSafeArea()
        .allowsHitTesting(false)
    }
}

/// One moment of the glow. `MovingGlow` plays the same with layers.
struct GlowBorder: View {
    static let cornerRadius: CGFloat = 12
    static let degreesPerSecond = 24.0
    static let breath = 0.44...1.0
    static let breathSpeed = 1.6

    let colors: [Color]
    let time: Double
    let stopped: Bool

    private static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: cornerRadius, style: .continuous) }

    static func soft(_ style: some ShapeStyle) -> some View {
        ZStack {
            shape.strokeBorder(style, lineWidth: 14).blur(radius: 18).opacity(0.75)
            shape.strokeBorder(style, lineWidth: 5).blur(radius: 5).opacity(0.85)
        }
    }

    var body: some View {
        let angle = Angle.degrees((time * Self.degreesPerSecond).truncatingRemainder(dividingBy: 360))
        let breathe = 0.72 + 0.28 * sin(time * Self.breathSpeed)
        let gradient = AngularGradient(colors: colors + [colors[0]], center: .center, angle: angle)
        ZStack {
            Self.soft(gradient).opacity(breathe)
            Self.shape.strokeBorder(gradient, lineWidth: 1.5).opacity(0.9)
        }
        .saturation(stopped ? 0 : 1)
        .opacity(stopped ? 0.5 : 1)
    }
}

enum OverlayPalette {
    static func colors(_ input: [Color]) -> [Color] {
        let base = input.isEmpty ? TangramColor.standard.map(\.color) : input
        return (0..<3).map { base[$0 % base.count] }
    }
}
#endif
