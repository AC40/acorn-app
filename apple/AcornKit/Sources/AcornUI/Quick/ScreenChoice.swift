#if os(macOS)
import AppKit
import SwiftUI

@MainActor
@Observable
final class ScreenChoice {
    typealias FindControl = @Sendable (CGPoint, ScreenWindow) async -> CGRect?

    @ObservationIgnored let screen: FrozenScreen
    private(set) var marked: CGRect?
    private(set) var isDragging = false
    @ObservationIgnored private(set) var wasInterrupted = false
    @ObservationIgnored private let findControl: FindControl?
    @ObservationIgnored private let onChosen: (CGRect) -> Void
    @ObservationIgnored private let onCancel: () -> Void
    @ObservationIgnored private var window: ScreenWindow?
    @ObservationIgnored private var pressedAt: CGPoint?
    @ObservationIgnored private var wanted: CGPoint?
    @ObservationIgnored private var isLooking = false
    @ObservationIgnored private var isOver = false

    init(_ screen: FrozenScreen, findControl: FindControl?, onChosen: @escaping (CGRect) -> Void, onCancel: @escaping () -> Void) {
        self.screen = screen
        self.findControl = findControl
        self.onChosen = onChosen
        self.onCancel = onCancel
    }

    func move(to point: CGPoint) {
        guard !isOver, pressedAt == nil else { return }
        guard screen.bounds.contains(point) else {
            marked = nil
            window = nil
            return
        }
        let under = screen.window(at: point)
        if marked == nil || under != window || findControl == nil { marked = under?.frame ?? screen.bounds }
        window = under
        wanted = point
        look()
    }

    func press(at point: CGPoint) {
        guard !isOver else { return }
        if marked?.contains(point) != true {
            marked = nil
            move(to: point)
        }
        pressedAt = point
    }

    func drag(to point: CGPoint) {
        guard !isOver, let pressedAt else { return }
        if !isDragging { isDragging = hypot(point.x - pressedAt.x, point.y - pressedAt.y) >= FrozenScreen.shortestDrag }
        if isDragging { marked = screen.area(from: pressedAt, to: point) }
    }

    func release(at point: CGPoint) {
        guard !isOver, pressedAt != nil else { return }
        drag(to: point)
        let chosen = marked
        pressedAt = nil
        isDragging = false
        guard let chosen else { return move(to: point) }
        isOver = true
        onChosen(chosen)
    }

    func cancel() {
        guard !isOver else { return }
        isOver = true
        onCancel()
    }

    func interrupt() {
        guard !isOver else { return }
        wasInterrupted = true
        cancel()
    }

    private func look() {
        guard let findControl, !isLooking, let point = wanted, let under = window else { return }
        isLooking = true
        wanted = nil
        Task {
            let found = await findControl(point, under)
            isLooking = false
            if pressedAt == nil, !isOver, window == under { marked = found ?? under.frame }
            if wanted != nil { look() }
        }
    }
}

final class ScreenChoicePanel: NSPanel {
    private let choice: ScreenChoice

    init(_ choice: ScreenChoice, on screen: NSRect) {
        self.choice = choice
        super.init(contentRect: screen, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        level = .screenSaver
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        hasShadow = false
        hidesOnDeactivate = false
        isReleasedWhenClosed = false
        animationBehavior = .none
        acceptsMouseMovedEvents = true
        title = ScreenChoiceSurface.name
        setAccessibilityLabel(ScreenChoiceSurface.name)
        contentView = ScreenChoiceSurface(choice)
        setFrame(screen, display: false)
    }

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }
    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }

    override func resignKey() {
        super.resignKey()
        choice.interrupt()
    }

    func showAtOnce() {
        contentView?.layoutSubtreeIfNeeded()
        displayIfNeeded()
        makeKeyAndOrderFront(nil)
    }
}

final class ScreenChoiceSurface: NSView {
    static let name = String(localized: "Choose an area of the screen")
    private let choice: ScreenChoice

    init(_ choice: ScreenChoice) {
        self.choice = choice
        super.init(frame: CGRect(origin: .zero, size: choice.screen.bounds.size))
        wantsLayer = true
        layer?.contents = choice.screen.image
        layer?.contentsGravity = .resize
        let drawing = NSHostingView(rootView: ScreenChoiceView(choice: choice))
        drawing.sizingOptions = []
        drawing.frame = bounds
        drawing.autoresizingMask = [.width, .height]
        addSubview(drawing)
        addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .cursorUpdate, .activeAlways, .inVisibleRect], owner: self))
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel(Self.name)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { nil }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        window?.makeFirstResponder(self)
    }

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func hitTest(_ point: NSPoint) -> NSView? { super.hitTest(point) == nil ? nil : self }

    private func point(_ event: NSEvent) -> CGPoint {
        let p = convert(event.locationInWindow, from: nil), origin = choice.screen.bounds.origin
        return CGPoint(x: p.x + origin.x, y: p.y + origin.y)
    }

    override func mouseMoved(with event: NSEvent) { choice.move(to: point(event)) }
    override func mouseExited(with event: NSEvent) { choice.move(to: CGPoint(x: CGFloat.infinity, y: 0)) }
    override func mouseDown(with event: NSEvent) { choice.press(at: point(event)) }
    override func mouseDragged(with event: NSEvent) { choice.drag(to: point(event)) }
    override func mouseUp(with event: NSEvent) { choice.release(at: point(event)) }
    override func rightMouseDown(with event: NSEvent) { choice.cancel() }
    override func cursorUpdate(with event: NSEvent) { NSCursor.crosshair.set() }
    override func resetCursorRects() { addCursorRect(bounds, cursor: .crosshair) }
    override func cancelOperation(_ sender: Any?) { choice.cancel() }

    override func keyDown(with event: NSEvent) {
        if event.keyCode == 53 { choice.cancel() }
    }
}

private nonisolated struct AroundTheArea: Shape {
    var area: CGRect
    var animatableData: CGRect.AnimatableData {
        get { area.animatableData }
        set { area.animatableData = newValue }
    }

    func path(in rect: CGRect) -> Path {
        var p = Path(rect)
        p.addRoundedRect(in: area, cornerSize: CGSize(width: Radius.xs, height: Radius.xs), style: .continuous)
        return p
    }
}

struct ScreenChoiceView: View {
    var choice: ScreenChoice
    @State private var isShown = false
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    private var area: CGRect? { choice.marked?.offsetBy(dx: -choice.screen.bounds.minX, dy: -choice.screen.bounds.minY) }

    var body: some View {
        ZStack(alignment: .topLeading) {
            AroundTheArea(area: area ?? .zero).fill(Color.black.opacity(0.32), style: FillStyle(eoFill: true))
            if let area {
                Color.clear
                    .acornOutline(radius: Radius.xs, stroke: AcornColor.accent, lineWidth: 2)
                    .frame(width: area.width, height: area.height)
                    .offset(x: area.minX, y: area.minY)
            }
        }
        .animation(choice.isDragging ? nil : Motion.quick, value: choice.marked)
        .overlay(alignment: .bottom) {
            hint.padding(.bottom, 96).opacity(choice.isDragging ? 0 : 1).animation(Motion.fade, value: choice.isDragging)
        }
        .opacity(isShown ? 1 : 0)
        .onAppear { withAnimation(Motion.fade) { isShown = true } }
        .ignoresSafeArea()
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
        .accessibilityHidden(true)
    }

    private var hint: some View {
        HStack(spacing: 12) {
            Text("Click an area or drag one").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
            HStack(spacing: 5) {
                KeyCap("esc", prominent: true)
                Text("Cancel").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
        }
        .lineLimit(1).fixedSize()
        .padding(.horizontal, 16).padding(.vertical, 10)
        .acornFloating(in: Capsule())
    }
}
#endif
