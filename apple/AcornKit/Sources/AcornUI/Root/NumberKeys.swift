import SwiftUI

@MainActor @Observable
final class NumberKeyHints {
    enum Kind { case rows, tabs }

    var shown: Kind?

    func row(_ index: Int?) -> String? { key("⌘", index, .rows) }
    func tab(_ index: Int?) -> String? { key("⌥", index, .tabs) }

    private func key(_ modifier: String, _ index: Int?, _ kind: Kind) -> String? {
        guard shown == kind, let index, index < 9 else { return nil }
        return "\(modifier)\(index + 1)"
    }
}

struct NumberedChoices {
    var count: Int
    var pick: (Int) -> Void

    init<Item>(_ items: [Item], pick: @escaping (Item) -> Void) {
        count = min(items.count, 9)
        self.pick = { pick(items[$0]) }
    }
}

extension View {
    func makesRoom(forKey key: String?, in height: CGFloat) -> some View {
        scaleEffect(key == nil ? 1 : 0.7)
            .offset(y: key == nil ? 0 : -height / 4)
            .frame(width: height, height: height)
            .overlay(alignment: .bottom) { if let key { KeyCap(key).fixedSize() } }
    }

    func numberedMenu(_ hints: NumberKeyHints, rows: NumberedChoices, tabs: NumberedChoices? = nil, isOn: Bool = true) -> some View {
        numberKeys(hints, rows: isOn ? rows : nil, tabs: isOn ? tabs : nil)
    }

    func numberedTabs<Tab>(_ hints: NumberKeyHints, _ tabs: [Tab], isOn: Bool = true, pick: @escaping (Tab) -> Void) -> some View {
        numberKeys(hints, rows: nil, tabs: isOn ? NumberedChoices(tabs, pick: pick) : nil)
    }

    @ViewBuilder private func numberKeys(_ hints: NumberKeyHints, rows: NumberedChoices?, tabs: NumberedChoices?) -> some View {
        #if os(macOS)
        background { NumberKeyPlace(hints: hints, rows: rows, tabs: tabs).accessibilityHidden(true) }
        #else
        self
        #endif
    }
}

#if os(macOS)
private struct NumberKeyPlace: NSViewRepresentable {
    var hints: NumberKeyHints
    var rows: NumberedChoices?
    var tabs: NumberedChoices?

    func makeNSView(context: Context) -> NumberKeys.Place {
        let place = NumberKeys.Place()
        updateNSView(place, context: context)
        return place
    }

    func updateNSView(_ place: NumberKeys.Place, context: Context) {
        place.hints = hints
        place.rows = rows
        place.tabs = tabs
    }
}

@MainActor
enum NumberKeys {
    final class Place: NSView {
        var hints: NumberKeyHints?
        var rows: NumberedChoices?
        var tabs: NumberedChoices?

        var isMenu: Bool { rows != nil }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            NumberKeys.places.removeAll { $0.view == nil || $0.view === self }
            if window != nil { NumberKeys.places.append(Weak(view: self)) }
        }
    }

    private struct Weak { weak var view: Place? }
    private static var places: [Weak] = []

    static func kind(of mods: NSEvent.ModifierFlags) -> NumberKeyHints.Kind? {
        switch mods {
        case .command: .rows
        case .option: .tabs
        default: nil
        }
    }

    static func take(_ event: NSEvent, mods: NSEvent.ModifierFlags, in window: NSWindow) -> Bool {
        guard let kind = kind(of: mods), let number = event.charactersIgnoringModifiers.flatMap({ Int($0) }), (1...9).contains(number),
              let (place, choices) = front(kind, in: window) else { return false }
        guard number <= choices.count else { return place.isMenu }
        if !event.isARepeat { choices.pick(number - 1) }
        return true
    }

    static func showHints(_ mods: NSEvent.ModifierFlags, in window: NSWindow) -> Bool {
        guard let kind = kind(of: mods), let (place, _) = front(kind, in: window) else { return false }
        place.hints?.shown = kind
        return true
    }

    static func hideHints() {
        for place in places.compactMap(\.view) where place.hints?.shown != nil { place.hints?.shown = nil }
    }

    private static func front(_ kind: NumberKeyHints.Kind, in window: NSWindow) -> (Place, NumberedChoices)? {
        guard window.attachedSheet == nil else { return nil }
        let shown = places.compactMap(\.view).filter { !$0.isHiddenOrHasHiddenAncestor }
        if let menu = shown.last(where: { $0.isMenu && ($0.window === window || $0.window?.parent === window) }) {
            return (kind == .rows ? menu.rows : menu.tabs).map { (menu, $0) }
        }
        guard kind == .tabs, (window.firstResponder as? NSText)?.isEditable != true,
              let page = shown.last(where: { $0.window === window && $0.tabs != nil }) else { return nil }
        return page.tabs.map { (page, $0) }
    }
}
#endif
