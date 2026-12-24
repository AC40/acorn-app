import AcornKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Says something through VoiceOver. Does nothing when it is off.
enum Speak {
    @MainActor static func now(_ text: String, urgent: Bool = false) {
        guard !text.isEmpty, isOn else { return }
        var words = AttributedString(text)
        words.accessibilitySpeechAnnouncementPriority = urgent ? .high : .default
        AccessibilityNotification.Announcement(words).post()
    }

    @MainActor static func now(_ a: Announcement) { now(a.text, urgent: a.isUrgent) }

    /// The words of a server's hint without its Markdown.
    @MainActor static func now(_ e: AcornError) {
        now([e.message, e.hint.map(PlainText.fromMarkdown)].compactMap { $0 }.joined(separator: " "), urgent: true)
    }

    @MainActor static var isOn: Bool {
        #if canImport(UIKit)
        UIAccessibility.isVoiceOverRunning
        #else
        NSWorkspace.shared.isVoiceOverEnabled
        #endif
    }
}

/// Increase Contrast (System Settings › Accessibility › Display). The palette
/// asks when a colour is resolved, so a change shows at once.
nonisolated public enum AcornContrast {
    /// Fixed for tests and pictures; nil follows the system.
    nonisolated(unsafe) public static var forced: Bool?
}

extension View {
    /// A row that is not a `Button`, because it holds controls of its own:
    /// a click, Return or Space opens it, and Tab reaches it when keyboard
    /// navigation is on (System Settings › Keyboard), as with any button.
    func opens(inset: CGFloat = 4, _ action: @escaping () -> Void) -> some View {
        contentShape(Rectangle())
            .modifier(RowVeil(inset: inset))
            .onTapGesture(perform: action)
            #if os(macOS)
            .focusable(interactions: .activate)
            .onKeyPress(keys: [.return, .space]) { _ in action(); return .handled }
            #endif
    }

    /// The words of such a row, as one button for VoiceOver.
    func readsAsButton(_ action: @escaping () -> Void) -> some View {
        accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction(.default, action)
    }

    /// One message for VoiceOver: a group that says who wrote it and when,
    /// with the text, code and buttons inside.
    func readsAsMessage(from name: String, at date: Date) -> some View {
        accessibilityElement(children: .contain)
            .accessibilityLabel("\(name), \(date.formatted(date: .omitted, time: .shortened))")
    }
}
