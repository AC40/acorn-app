#if os(macOS)
import SwiftUI

struct FloatingDetails: ViewModifier {
    @Environment(AppModel.self) private var app

    private var chat: ChatEntry? { app.floatsDetails && !app.hasPanel && app.panel == nil ? app.currentChat : nil }

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .trailing) {
                ZStack(alignment: .trailing) {
                    if chat != nil {
                        ClickBeside { app.floatsDetails = false }.ignoresSafeArea()
                            .accessibilityElement()
                            .accessibilityLabel("Close details")
                            .accessibilityAddTraits(.isButton)
                            .accessibilityAction { app.floatsDetails = false }
                            .accessibilityIdentifier("details.beside")
                    }
                    if let chat {
                        ChatInspector(chat: chat)
                            .frame(width: MacMainView.panel(300))
                            .clipShape(RoundedRectangle(cornerRadius: Radius.panel, style: .continuous))
                            .acornFloating(radius: Radius.panel)
                            .padding([.trailing, .bottom], MacMainView.sidebarMargin)
                            .accessibilityIdentifier("details.floating")
                            .transition(.floatInFromTrailing)
                    }
                }
                .animation(chat == nil ? Motion.exit : Motion.enter, value: chat != nil)
            }
            .onChange(of: app.selection) { app.floatsDetails = false }
            .onChange(of: app.panel) { if app.panel != nil { app.floatsDetails = false } }
            .onChange(of: app.hasPanel) { _, fits in
                guard fits, app.floatsDetails else { return }
                app.floatsDetails = false
                app.showsInspector = true
            }
    }
}

extension View {
    func floatingDetails() -> some View { modifier(FloatingDetails()) }
}

struct ClickBeside: NSViewRepresentable {
    var run: () -> Void

    func makeNSView(context: Context) -> Catcher { Catcher() }
    func updateNSView(_ view: Catcher, context: Context) { view.run = run }

    final class Catcher: NSView {
        var run: () -> Void = {}

        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
        override func mouseDown(with event: NSEvent) { run() }

        override func scrollWheel(with event: NSEvent) {
            isHidden = true
            let below = window?.contentView?.superview.flatMap { $0.hitTest($0.convert(event.locationInWindow, from: nil)) }
            isHidden = false
            below?.scrollWheel(with: event)
        }
    }
}

struct PanePages: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        let page = app.panel
        ZStack {
            if let chat = app.currentChat {
                ChatInspector(chat: chat)
                    .opacity(page == nil ? 1 : 0)
                    .allowsHitTesting(page == nil)
                    .accessibilityHidden(page != nil)
            }
            if let page {
                PanelView(content: page).id(page).transition(.floatInFromTrailing)
            }
        }
        .animation(page == nil ? Motion.exit : Motion.enter, value: page)
    }
}
#endif
