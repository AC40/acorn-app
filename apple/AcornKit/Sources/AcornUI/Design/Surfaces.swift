import SwiftUI

extension View {
    @ViewBuilder
    func acornFloating(in shape: some InsettableShape, tint: Color? = nil, holdsButtons: Bool = false, unlessInside anotherGlass: Bool = false, besideBarButtons: Bool = false) -> some View {
        #if os(macOS)
        background {
            if !anotherGlass {
                shape.fill(.ultraThinMaterial.shadow(.drop(color: .black.opacity(0.14), radius: 10, y: 4)))
                shape.fill(tint ?? AcornColor.floatingTint)
            }
        }
        .overlay(shape.strokeBorder(anotherGlass ? .clear : AcornColor.hairlineStrong).allowsHitTesting(false))
        #else
        modifier(FloatingGlass(shape: shape, tint: tint, interactive: holdsButtons, isOn: !anotherGlass, isPlain: besideBarButtons))
        #endif
    }

    func acornFloating(radius: CGFloat = Radius.l) -> some View {
        acornFloating(in: RoundedRectangle(cornerRadius: radius, style: .continuous))
    }

    func acornSurface(_ fill: Color = AcornColor.surface, radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline,
                             lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .acornOutline(radius: radius, stroke: stroke, lineWidth: lineWidth, dash: dash)
    }

    func acornRequest() -> some View {
        padding(12).acornSurface(AcornColor.request, stroke: AcornColor.hairlineStrong)
    }

    func acornWell(radius: CGFloat = Radius.m, stroke: Color = .clear) -> some View {
        acornSurface(AcornColor.control, radius: radius, stroke: stroke)
    }

    func acornClipped(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline) -> some View {
        clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous)).acornOutline(radius: radius, stroke: stroke)
    }

    func acornOutline(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline, lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius, style: .continuous)
            .strokeBorder(stroke, style: StrokeStyle(lineWidth: lineWidth, dash: dash)).allowsHitTesting(false))
    }

    func acornPill(_ fill: Color = AcornColor.surface, stroke: Color = AcornColor.hairline) -> some View {
        background(fill, in: Capsule())
            .overlay(Capsule().strokeBorder(stroke).allowsHitTesting(false))
    }
}

public struct SolidPage: View {
    public init() {}
    public var body: some View {
        ZStack {
            if AcornTheme.current.isTranslucent { Color(light: .rgb(0xF4F6F9), dark: .rgb(0x17191D)) }
            AcornColor.canvas
        }
    }
}

struct ActionBar<Content: View>: View {
    static var height: CGFloat { textScaled(30) }
    @ViewBuilder var content: Content

    var body: some View {
        HStack(spacing: 1) { content }
            .padding(.horizontal, 3)
            .frame(height: Self.height)
            .acornFloating(in: Capsule())
            .fixedSize()
    }
}

struct ActionBarDivider: View {
    var body: some View {
        Rectangle().fill(AcornColor.hairlineStrong).frame(width: 1, height: 14).padding(.horizontal, 3)
    }
}

extension EnvironmentValues {
    @Entry var standsInSidePane = false
}

struct ThreadGround: ViewModifier {
    @Environment(\.standsInSidePane) private var standsInPane
    @State private var roomOfBar: CGFloat = 0

    func body(content: Content) -> some View {
        if standsInPane {
            content
                .onScrollGeometryChange(for: CGFloat.self) { $0.contentInsets.bottom } action: { _, room in roomOfBar = room }
                .mask {
                    VStack(spacing: 0) {
                        LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom).frame(height: PaneFade.top)
                        Color.black
                        LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom).frame(height: PaneFade.bottom)
                        Color.clear.frame(height: max(0, roomOfBar))
                    }
                    .ignoresSafeArea()
                }
        } else {
            content.background(AcornColor.canvas)
        }
    }
}

nonisolated enum PaneFade {
    static let top: CGFloat = 14
    static let bottom: CGFloat = 18
}

#if os(macOS)
extension View {
    func acornSidePane() -> some View { modifier(SidePane()) }
}

private struct SidePane: ViewModifier {
    static let inset: CGFloat = 8
    static let radius: CGFloat = 18
    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: Self.radius, style: .continuous) }

    func body(content: Content) -> some View {
        content
            .environment(\.standsInSidePane, true)
            .safeAreaPadding([.horizontal, .bottom], Self.inset)
            .mask { shape.padding(Self.inset).ignoresSafeArea() }
            .background {
                shape.fill(AcornColor.paneLift).glassEffect(.regular, in: shape)
                    .padding(Self.inset).ignoresSafeArea()
            }
            .background { AcornColor.canvas.ignoresSafeArea() }
            .withoutSystemPaneRim()
    }
}

extension View {
    func withoutSystemPaneRim() -> some View { background { SystemPaneRim().allowsHitTesting(false).accessibilityHidden(true) } }
}

struct SystemPaneRim: NSViewRepresentable {
    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ view: Probe, context: Context) { view.cut() }

    final class Probe: NSView {
        nonisolated static let rim: CGFloat = 2
        private weak var watched: NSView?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            cut()
        }

        override func viewDidMoveToSuperview() {
            super.viewDidMoveToSuperview()
            cut()
        }

        override func setFrameSize(_ size: NSSize) {
            super.setFrameSize(size)
            cut()
        }

        func cut() {
            guard let glass = Self.systemGlass(around: self), let layer = glass.layer else { return }
            if watched !== glass {
                if let watched { NotificationCenter.default.removeObserver(self, name: NSView.frameDidChangeNotification, object: watched) }
                watched = glass
                glass.postsFrameChangedNotifications = true
                NotificationCenter.default.addObserver(self, selector: #selector(glassMoved), name: NSView.frameDidChangeNotification, object: glass)
            }
            let frame = Self.kept(of: layer.bounds, paneIsTrailing: glass.superview.map { $0.frame.minX > 0 } ?? true)
            guard layer.mask?.frame != frame else { return }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            let mask = layer.mask ?? CALayer()
            mask.backgroundColor = NSColor.black.cgColor
            mask.frame = frame
            layer.mask = mask
            CATransaction.commit()
        }

        @objc private func glassMoved() { cut() }

        nonisolated static func kept(of bounds: CGRect, paneIsTrailing: Bool) -> CGRect {
            CGRect(x: bounds.minX + (paneIsTrailing ? rim : 0), y: bounds.minY, width: max(0, bounds.width - rim), height: bounds.height)
        }

        static func systemGlass(around view: NSView) -> NSGlassEffectView? {
            var next = view.superview
            while let now = next {
                if let glass = now as? NSGlassEffectView, now.superview?.superview is NSSplitView { return glass }
                next = now.superview
            }
            return nil
        }
    }
}
#endif

#if os(iOS)
extension View {
    @ViewBuilder func acornLiftGround(_ shows: Bool = true) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.l, style: .continuous).inset(by: -8)
        if shows { background(AcornColor.canvas, in: shape).contentShape(.contextMenuPreview, shape) } else { self }
    }
}

/// Glass over a picture or a dark block turns dark by itself, in a light
/// theme too, and flips the colours of what is on it: the message field was
/// grey with white, or black, text. So the content keeps the app's own scheme
/// and gets the theme's floating colour under it.
private struct FloatingGlass<S: InsettableShape>: ViewModifier {
    var shape: S
    var tint: Color?
    var interactive: Bool
    var isOn: Bool
    var isPlain: Bool
    @Environment(\.colorScheme) private var scheme

    func body(content: Content) -> some View {
        if isPlain {
            content.glassEffect(.regular.interactive(interactive), in: shape)
        } else if interactive {
            inThemeColor(content)
        } else {
            content.background { inThemeColor(Color.clear).id(scheme) }
        }
    }

    private func inThemeColor(_ content: some View) -> some View {
        content
            .background { if tint == nil, isOn { shape.fill(AcornColor.floatingTint).allowsHitTesting(false) } }
            .environment(\.colorScheme, scheme)
            .glassEffect(isOn ? .regular.tint(tint).interactive(interactive) : .identity, in: shape)
    }
}
struct HeldGround: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        Rectangle().fill(.ultraThinMaterial)
            .overlay(Color.black.opacity(scheme == .dark ? 0.35 : 0.12))
            .ignoresSafeArea()
    }
}
#endif
