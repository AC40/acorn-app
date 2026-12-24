#if os(macOS)
import AppKit
import SwiftUI
import UniformTypeIdentifiers
import AcornKit

/// A key the composer handles itself before the text view does.
struct ComposerKey {
    enum Name { case `return`, up, down, tab, escape }
    var name: Name
    var shift = false
    var option = false
    var command = false
    var control = false
    var plain: Bool { !shift && !option && !command && !control }
}

/// What the composer can ask of its text view: focus, place the cursor,
/// and where the cursor is.
@MainActor
final class ComposerEditor {
    fileprivate weak var view: ComposerNSTextView?

    var hasFocus: Bool { view.map { $0.window?.firstResponder === $0 } ?? false }

    func focus() {
        guard let view, let window = view.window else { return }
        if window.firstResponder !== view { window.makeFirstResponder(view) }
    }

    /// Puts the cursor at a UTF-16 offset (clamped) and shows it.
    func select(_ range: NSRange) {
        guard let view else { return }
        let length = (view.string as NSString).length
        let s = min(max(range.location, 0), length)
        let e = min(s + max(range.length, 0), length)
        view.setSelectedRange(NSRange(location: s, length: e - s))
        view.scrollRangeToVisible(view.selectedRange())
    }

    func moveToEnd() { select(NSRange(location: (view?.string as NSString?)?.length ?? 0, length: 0)) }

    /// The cursor is on the first or last line as drawn (long lines wrap).
    func cursorOnFirstLine() -> Bool { view?.cursorOnEdgeLine(first: true) ?? true }
    func cursorOnLastLine() -> Bool { view?.cursorOnEdgeLine(first: false) ?? true }
}

/// The Mac message field: an AppKit text view, so that it behaves like a
/// real editor. Several lines (⇧↩ or ⌥↩), lists that continue, Tab to
/// nest, ⌘B ⌘I ⌘E for Markdown, undo, spelling, pasted pictures and
/// files become attachments, a link from an address pasted over words.
struct ComposerTextView: NSViewRepresentable {
    @Binding var text: String
    /// The selection in UTF-16 units, as the text view reports it.
    @Binding var selection: NSRange
    @Binding var isFocused: Bool
    var editor: ComposerEditor
    var font: NSFont = .systemFont(ofSize: 14)
    var maxLines: Int = 12
    /// A key the composer handles; true when it did.
    var onKey: (ComposerKey) -> Bool
    /// Files pasted or dropped in.
    var onFiles: ([URL]) -> Void
    /// A picture pasted from the clipboard (PNG data).
    var onImage: (Data) -> Void
    /// A long text pasted from the clipboard.
    var onLongText: (String) -> Void
    var onDropTargeted: (Bool) -> Void = { _ in }
    /// While the user dictates: the text without the dictated words. The words
    /// change many times; all of them are one step to undo at the end.
    var dictating: String?
    /// ⌘Z while the user dictates.
    var onUndoDictation: () -> Void = {}

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.drawsBackground = false
        scroll.borderType = .noBorder
        scroll.hasVerticalScroller = true
        scroll.hasHorizontalScroller = false
        scroll.autohidesScrollers = true
        scroll.scrollerStyle = .overlay
        scroll.verticalScrollElasticity = .none
        scroll.contentView.drawsBackground = false

        let view = ComposerNSTextView(frame: .zero)
        view.delegate = context.coordinator
        view.owner = context.coordinator
        view.isRichText = false
        view.importsGraphics = false
        view.allowsUndo = true
        view.usesFindBar = false
        view.usesFontPanel = false
        view.drawsBackground = false
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.isAutomaticTextReplacementEnabled = true
        view.isAutomaticSpellingCorrectionEnabled = false
        view.isContinuousSpellCheckingEnabled = true
        view.isGrammarCheckingEnabled = false
        view.isAutomaticLinkDetectionEnabled = false
        view.isAutomaticDataDetectionEnabled = false
        view.smartInsertDeleteEnabled = false
        view.textContainerInset = .zero
        view.textContainer?.lineFragmentPadding = 0
        view.textContainer?.widthTracksTextView = true
        view.isVerticallyResizable = true
        view.isHorizontallyResizable = false
        view.autoresizingMask = [.width]
        view.minSize = .zero
        view.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        view.setAccessibilityIdentifier("composer.text")
        view.registerForDraggedTypes([.fileURL])
        scroll.documentView = view
        editor.view = view
        context.coordinator.apply(to: view)
        view.string = text
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        context.coordinator.parent = self
        guard let view = scroll.documentView as? ComposerNSTextView else { return }
        editor.view = view
        context.coordinator.apply(to: view)
        defer { context.coordinator.followDictation(view) }
        if !context.coordinator.syncFromState(view), view.selectedRange() != selection, !view.hasMarkedText(),
                  NSMaxRange(selection) <= (view.string as NSString).length {
            view.setSelectedRange(selection)
            view.scrollRangeToVisible(selection)
        }
    }

    /// One line high when empty, growing with the text up to `maxLines`, then it scrolls.
    func sizeThatFits(_ proposal: ProposedViewSize, nsView scroll: NSScrollView, context: Context) -> CGSize? {
        guard let view = scroll.documentView as? NSTextView, let manager = view.layoutManager, let container = view.textContainer else { return nil }
        let line = view.layoutManager?.defaultLineHeight(for: font) ?? 17
        let width = proposal.width ?? scroll.frame.width
        // Never flexible: one line until the width is known.
        guard width.isFinite, width > 0 else { return CGSize(width: max(width.isFinite ? width : 0, 0), height: ceil(line)) }
        if abs(container.size.width - width) > 0.5 {
            container.size = NSSize(width: width, height: CGFloat.greatestFiniteMagnitude)
        }
        manager.ensureLayout(for: container)
        let used = max(manager.usedRect(for: container).height, line)
        return CGSize(width: width, height: min(ceil(used), ceil(line * CGFloat(maxLines))))
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var parent: ComposerTextView
        var updating = false
        init(_ parent: ComposerTextView) { self.parent = parent }

        /// Takes a text the composer set (a choice from the menu, a cleared
        /// field after sending, typing that started elsewhere) into the view:
        /// one undoable step, the cursor where the composer put it. The view
        /// also calls this before each key, so that a key that comes before
        /// SwiftUI's next update does not work on the old text.
        @discardableResult
        func syncFromState(_ view: NSTextView) -> Bool {
            let text = parent.text
            guard view.string != text, !view.hasMarkedText() else { return false }
            updating = true
            let quiet = before != nil || parent.dictating != nil
            if quiet { view.undoManager?.disableUndoRegistration() }
            defer { if quiet { view.undoManager?.enableUndoRegistration() } }
            let whole = NSRange(location: 0, length: (view.string as NSString).length)
            if view.shouldChangeText(in: whole, replacementString: text) {
                // With the field's font and colour (an empty view has none to pass on).
                view.textStorage?.replaceCharacters(in: whole, with: NSAttributedString(string: text, attributes: view.typingAttributes))
                view.didChangeText()
            } else {
                view.string = text
            }
            updating = false
            let length = (text as NSString).length
            let selection = parent.selection
            let s = min(selection.location, length)
            view.setSelectedRange(NSRange(location: s, length: min(selection.length, length - s)))
            view.scrollRangeToVisible(view.selectedRange())
            return true
        }

        /// The text without the words while dictation runs.
        private(set) var before: String?
        private var typedMeanwhile = false

        /// When dictation ends: puts its words in again as one step, so that
        /// ⌘Z takes them out together.
        func followDictation(_ view: NSTextView) {
            let was = before
            before = parent.dictating
            guard let was, before == nil else { return }
            let now = view.string, cursor = view.selectedRange()
            let typed = typedMeanwhile
            typedMeanwhile = false
            // Steps from before no longer fit a text that was also typed in.
            if typed { view.undoManager?.removeAllActions() }
            guard now != was else { return }
            updating = true
            view.undoManager?.disableUndoRegistration()
            replace(all: view, with: was)
            view.undoManager?.enableUndoRegistration()
            view.breakUndoCoalescing()
            replace(all: view, with: now)
            view.breakUndoCoalescing()
            view.undoManager?.setActionName("Dictation")
            view.setSelectedRange(cursor)
            updating = false
        }

        private func replace(all view: NSTextView, with text: String) {
            let whole = NSRange(location: 0, length: (view.string as NSString).length)
            guard view.shouldChangeText(in: whole, replacementString: text) else { return }
            view.textStorage?.replaceCharacters(in: whole, with: NSAttributedString(string: text, attributes: view.typingAttributes))
            view.didChangeText()
        }

        func apply(to view: NSTextView) {
            if view.font != parent.font { view.font = parent.font }
            let ink = NSColor(AcornColor.ink)
            view.textColor = ink
            view.insertionPointColor = NSColor(AcornColor.accent)
            var attrs = view.typingAttributes
            attrs[.font] = parent.font
            attrs[.foregroundColor] = ink
            view.typingAttributes = attrs
            // A new theme or font: the text already there follows.
            let style = "\(parent.font)|\(AcornTheme.current)"
            if style != lastStyle, let storage = view.textStorage, storage.length > 0 {
                storage.addAttributes([.font: parent.font, .foregroundColor: ink], range: NSRange(location: 0, length: storage.length))
            }
            lastStyle = style
        }
        private var lastStyle = ""

        func textDidChange(_ notification: Notification) {
            guard !updating, let view = notification.object as? NSTextView else { return }
            if before != nil { typedMeanwhile = true }
            if parent.text != view.string { parent.text = view.string }
            if parent.selection != view.selectedRange() { parent.selection = view.selectedRange() }
            view.enclosingScrollView?.invalidateIntrinsicContentSize()
            // The height follows the text.
            view.enclosingScrollView?.superview?.needsLayout = true
        }

        func textViewDidChangeSelection(_ notification: Notification) {
            guard !updating, let view = notification.object as? NSTextView, !view.hasMarkedText() else { return }
            let r = view.selectedRange()
            if parent.selection != r { parent.selection = r }
        }

        func focusChanged(_ focused: Bool) {
            if parent.isFocused != focused { parent.isFocused = focused }
        }

        /// Pastes and drops: files and pictures are attachments; an address
        /// over selected words is a link; anything else is plain text.
        func paste(into view: ComposerNSTextView, from board: NSPasteboard) -> Bool {
            if let urls = board.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
                parent.onFiles(urls)
                return true
            }
            let string = board.string(forType: .string)
            // A picture copied from a browser brings its address as text too:
            // the picture is what was meant. Text with a picture of itself
            // (Word, Keynote) stays text.
            if string?.isEmpty != false || ComposerPasteboard.isAddressOnly(string ?? ""), let png = ComposerPasteboard.png(from: board) {
                parent.onImage(png)
                return true
            }
            guard let string else { return false }
            if let edit = ComposerEditing.pasteLink(in: view.string, selection: view.selectedRange(), pasted: string) {
                view.apply(edit)
                return true
            }
            // Line ends from Windows and old Macs become plain new lines.
            let clean = string.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
            if LongPaste.isLong(clean) {
                parent.onLongText(clean)
                return true
            }
            view.insertText(clean, replacementRange: view.selectedRange())
            return true
        }
    }
}

/// Where the message field pastes from. The off-screen checks use a
/// clipboard of their own, never the user's.
@MainActor
public enum ComposerPasteboard {
    public static var current: NSPasteboard = .general

    /// Picture types the field takes (a screenshot, a copied photo or web picture).
    static let imageTypes: [NSPasteboard.PasteboardType] = [.png, .tiff, NSPasteboard.PasteboardType("public.jpeg"),
                                                            NSPasteboard.PasteboardType("public.heic"), NSPasteboard.PasteboardType("com.compuserve.gif")]

    /// The board holds a picture or a file: worth a paste even without text.
    static func hasAttachment(_ board: NSPasteboard) -> Bool {
        board.availableType(from: imageTypes + [.fileURL]) != nil
    }

    /// The picture on the board as PNG, whatever form it came in.
    static func png(from board: NSPasteboard) -> Data? {
        if let data = board.data(forType: .png) { return data }
        guard board.availableType(from: imageTypes) != nil, let image = NSImage(pasteboard: board),
              let tiff = image.tiffRepresentation else { return nil }
        return NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:])
    }

    /// One web or file address and nothing else.
    static func isAddressOnly(_ s: String) -> Bool {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, !t.contains(where: \.isWhitespace), let url = URL(string: t), let scheme = url.scheme?.lowercased() else { return false }
        return ["http", "https", "file"].contains(scheme)
    }
}

/// The text view behind the Mac message field.
final class ComposerNSTextView: NSTextView {
    weak var owner: ComposerTextView.Coordinator?

    override var acceptsFirstResponder: Bool { true }

    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder()
        if ok { owner?.focusChanged(true) }
        return ok
    }

    override func resignFirstResponder() -> Bool {
        let ok = super.resignFirstResponder()
        if ok { owner?.focusChanged(false) }
        return ok
    }

    /// Applies an edit as one undoable step, as typing would.
    func apply(_ edit: ComposerEdit) {
        if edit.range.length > 0 || !edit.text.isEmpty {
            breakUndoCoalescing()
            insertText(edit.text, replacementRange: edit.range)
            breakUndoCoalescing()
        }
        setSelectedRange(edit.selection)
        scrollRangeToVisible(edit.selection)
    }

    override func keyDown(with event: NSEvent) {
        // While an input method composes (Japanese, Chinese, accents), its keys are its own.
        guard !hasMarkedText(), let owner else { return super.keyDown(with: event) }
        owner.syncFromState(self)
        let flags = event.modifierFlags
        var name: ComposerKey.Name?
        switch event.keyCode {
        case 36, 76: name = .return
        case 126: name = .up
        case 125: name = .down
        case 48: name = .tab
        case 53: name = .escape
        default: break
        }
        if let name {
            let key = ComposerKey(name: name, shift: flags.contains(.shift), option: flags.contains(.option),
                                  command: flags.contains(.command), control: flags.contains(.control))
            if owner.parent.onKey(key) { return }
            if handleEditingKey(key) { return }
        }
        super.keyDown(with: event)
    }

    /// Return, Tab and Shift-Tab in lists; Shift- and Option-Return for a new line.
    private func handleEditingKey(_ key: ComposerKey) -> Bool {
        switch key.name {
        case .return:
            guard !key.command, !key.control else { return false }
            if let edit = ComposerEditing.newLine(in: string, selection: selectedRange()) {
                apply(edit)
            } else {
                insertText("\n", replacementRange: selectedRange())
            }
            return true
        case .tab:
            guard !key.command, !key.control, !key.option else { return false }
            let edit = key.shift
                ? ComposerEditing.outdent(in: string, selection: selectedRange())
                : ComposerEditing.indent(in: string, selection: selectedRange())
            if let edit { apply(edit); return true }
            // Outside a list Tab leaves the field, as in other Mac fields.
            if key.shift { window?.selectPreviousKeyView(nil) } else { window?.selectNextKeyView(nil) }
            return true
        default:
            return false
        }
    }

    /// ⌘B, ⌘I, ⌘E and ⇧⌘X write Markdown around the selection.
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard window?.firstResponder === self, !hasMarkedText() else { return super.performKeyEquivalent(with: event) }
        owner?.syncFromState(self)
        let flags = event.modifierFlags.intersection([.command, .shift, .option, .control])
        let key = event.charactersIgnoringModifiers?.lowercased()
        var marker: String?
        if flags == .command {
            switch key {
            case "z" where owner?.before != nil:
                owner?.parent.onUndoDictation()
                return true
            case "b": marker = "**"
            case "i": marker = "_"
            case "e": marker = "`"
            default: break
            }
        } else if flags == [.command, .shift], key == "x" {
            marker = "~~"
        }
        if let marker {
            apply(ComposerEditing.toggleWrap(in: string, selection: selectedRange(), marker: marker))
            return true
        }
        return super.performKeyEquivalent(with: event)
    }

    /// Edit › Undo while the user dictates.
    @objc func undo(_ sender: Any?) { owner?.parent.onUndoDictation() }

    nonisolated override func responds(to selector: Selector!) -> Bool {
        if selector == NSSelectorFromString("undo:"), Thread.isMainThread { return MainActor.assumeIsolated { owner?.before != nil } }
        return super.responds(to: selector)
    }

    /// A character typed over a selection that opens a pair wraps it.
    override func insertText(_ insertString: Any, replacementRange: NSRange) {
        if let s = insertString as? String, !hasMarkedText(), replacementRange.location == NSNotFound,
           let edit = ComposerEditing.wrapSelection(in: string, selection: selectedRange(), typed: s) {
            breakUndoCoalescing()
            super.insertText(edit.text, replacementRange: edit.range)
            setSelectedRange(edit.selection)
            return
        }
        super.insertText(insertString, replacementRange: replacementRange)
    }

    // A plain text view turns Paste off when the board holds no text: a
    // picture or a file alone could not be pasted with ⌘V or the menu.
    override var readablePasteboardTypes: [NSPasteboard.PasteboardType] {
        super.readablePasteboardTypes + ComposerPasteboard.imageTypes + [.fileURL]
    }

    override func validateUserInterfaceItem(_ item: any NSValidatedUserInterfaceItem) -> Bool {
        if item.action == #selector(paste(_:)) || item.action == #selector(pasteAsPlainText(_:)),
           ComposerPasteboard.hasAttachment(ComposerPasteboard.current) { return isEditable }
        return super.validateUserInterfaceItem(item)
    }

    override func paste(_ sender: Any?) {
        owner?.syncFromState(self)
        if owner?.paste(into: self, from: ComposerPasteboard.current) == true { return }
        super.paste(sender)
    }

    override func pasteAsPlainText(_ sender: Any?) {
        if owner?.paste(into: self, from: ComposerPasteboard.current) == true { return }
        super.pasteAsPlainText(sender)
    }

    // Files dropped on the text are attachments, not their paths.
    private func fileURLs(_ info: NSDraggingInfo) -> [URL] {
        (info.draggingPasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL]) ?? []
    }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
        if !fileURLs(sender).isEmpty {
            owner?.parent.onDropTargeted(true)
            return .copy
        }
        return super.draggingEntered(sender)
    }

    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        fileURLs(sender).isEmpty ? super.draggingUpdated(sender) : .copy
    }

    override func draggingExited(_ sender: NSDraggingInfo?) {
        owner?.parent.onDropTargeted(false)
        super.draggingExited(sender)
    }

    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        let urls = fileURLs(sender)
        owner?.parent.onDropTargeted(false)
        if !urls.isEmpty {
            owner?.parent.onFiles(urls)
            return true
        }
        return super.performDragOperation(sender)
    }

    /// True when the cursor is on the first (or last) line as drawn.
    func cursorOnEdgeLine(first: Bool) -> Bool {
        let length = (string as NSString).length
        guard length > 0 else { return true }
        let r = selectedRange()
        return first ? lineTop(r.location) <= lineTop(0) + 0.5 : lineTop(NSMaxRange(r)) >= lineTop(length) - 0.5
    }

    /// The top of the drawn line that holds the cursor at a character offset.
    private func lineTop(_ at: Int) -> CGFloat {
        guard let manager = layoutManager, let container = textContainer else { return 0 }
        manager.ensureLayout(for: container)
        let ns = string as NSString
        if at >= ns.length {
            // After a final new line the cursor sits on an extra, empty line.
            if ns.length == 0 || ns.character(at: ns.length - 1) == 10 { return manager.extraLineFragmentRect.minY }
            return manager.lineFragmentRect(forGlyphAt: manager.glyphIndexForCharacter(at: ns.length - 1), effectiveRange: nil).minY
        }
        return manager.lineFragmentRect(forGlyphAt: manager.glyphIndexForCharacter(at: at), effectiveRange: nil).minY
    }

    /// The view is at least as tall as its scroll view, so that a click
    /// anywhere in the field puts the cursor in it.
    override func setFrameSize(_ newSize: NSSize) {
        var size = newSize
        if let clip = enclosingScrollView?.contentView { size.height = max(size.height, clip.bounds.height) }
        super.setFrameSize(size)
    }

    /// Escape is the composer's (or the window's), not word completion.
    override func doCommand(by selector: Selector) {
        if selector == #selector(cancelOperation(_:)) {
            nextResponder?.doCommand(by: selector)
            return
        }
        if ThreadPaging.handle(selector, in: self) { return }
        super.doCommand(by: selector)
    }
}
#endif
