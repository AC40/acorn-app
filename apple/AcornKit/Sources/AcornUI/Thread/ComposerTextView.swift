#if os(macOS)
import AppKit
import SwiftUI
import UniformTypeIdentifiers
import AcornKit

struct ComposerKey {
    enum Name { case `return`, up, down, tab, escape }
    var name: Name
    var shift = false
    var option = false
    var command = false
    var control = false
    var plain: Bool { !shift && !option && !command && !control }
}

@MainActor
final class ComposerEditor {
    fileprivate weak var view: ComposerNSTextView?

    private var wantsFocus = false

    func focus() {
        guard let view, let window = view.window else { wantsFocus = true; return }
        wantsFocus = false
        if window.firstResponder !== view { window.makeFirstResponder(view) }
    }

    fileprivate func enteredWindow() {
        if wantsFocus { focus() }
    }

    func cursorOnFirstLine() -> Bool { view?.cursorOnEdgeLine(first: true) ?? true }
    func cursorOnLastLine() -> Bool { view?.cursorOnEdgeLine(first: false) ?? true }
}

struct ComposerTextView: NSViewRepresentable {
    @Binding var text: String
    @Binding var selection: NSRange
    var editor: ComposerEditor
    var font: NSFont = .systemFont(ofSize: 14)
    var maxLines: Int = 12
    var identifier = "composer.text"
    var takesDroppedPictures = false
    var onKey: (ComposerKey) -> Bool
    var onFiles: ([URL]) -> Void
    var onImage: (Data) -> Void
    var onLongText: (String) -> Void
    var onDropTargeted: (Bool) -> Void = { _ in }
    var onPage: (ThreadPage) -> Void = { _ in }
    var dictating: String?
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

        let view = ComposerNSTextView(usingTextLayoutManager: false)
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
        view.setAccessibilityIdentifier(identifier)
        view.setAccessibilityLabel(String(localized: "Message"))
        view.registerForDraggedTypes([.fileURL] + (takesDroppedPictures ? ComposerPasteboard.imageTypes : []))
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

    func sizeThatFits(_ proposal: ProposedViewSize, nsView scroll: NSScrollView, context: Context) -> CGSize? {
        fit(proposal, in: scroll, measure: context.coordinator.measure)
    }

    func fit(_ proposal: ProposedViewSize, in scroll: NSScrollView, measure: ComposerMeasure) -> CGSize? {
        guard let view = scroll.documentView as? NSTextView else { return nil }
        let line = measure.lineHeight(font)
        let width = proposal.width ?? scroll.frame.width
        guard width.isFinite, width > 0 else { return CGSize(width: max(width.isFinite ? width : 0, 0), height: ceil(line)) }
        let used = max(measure.height(of: view.string, font: font, width: width), line)
        return CGSize(width: width, height: min(ceil(used), ceil(line * CGFloat(maxLines))))
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var parent: ComposerTextView
        var updating = false
        let measure = ComposerMeasure()
        init(_ parent: ComposerTextView) { self.parent = parent }

        @discardableResult
        func syncFromState(_ view: NSTextView) -> Bool {
            let text = parent.text
            guard view.string != text, !view.hasMarkedText() else { return false }
            updating = true
            let quiet = before != nil || parent.dictating != nil
            if quiet { view.undoManager?.disableUndoRegistration() }
            defer { if quiet { view.undoManager?.enableUndoRegistration() } }
            if !replace(all: view, with: text) { view.string = text }
            updating = false
            let length = (text as NSString).length
            let selection = parent.selection
            let s = min(selection.location, length)
            view.setSelectedRange(NSRange(location: s, length: min(selection.length, length - s)))
            view.scrollRangeToVisible(view.selectedRange())
            return true
        }

        private(set) var before: String?
        private var typedMeanwhile = false

        func followDictation(_ view: NSTextView) {
            let was = before
            before = parent.dictating
            guard let was, before == nil else { return }
            let now = view.string, cursor = view.selectedRange()
            let typed = typedMeanwhile
            typedMeanwhile = false
            if typed { view.undoManager?.removeAllActions() }
            guard now != was else { return }
            updating = true
            view.undoManager?.disableUndoRegistration()
            replace(all: view, with: was)
            view.undoManager?.enableUndoRegistration()
            view.breakUndoCoalescing()
            replace(all: view, with: now)
            view.breakUndoCoalescing()
            view.undoManager?.setActionName(String(localized: "Dictation"))
            view.setSelectedRange(cursor)
            updating = false
        }

        @discardableResult
        private func replace(all view: NSTextView, with text: String) -> Bool {
            let whole = NSRange(location: 0, length: (view.string as NSString).length)
            guard view.shouldChangeText(in: whole, replacementString: text) else { return false }
            view.textStorage?.replaceCharacters(in: whole, with: NSAttributedString(string: text, attributes: view.typingAttributes))
            view.didChangeText()
            return true
        }

        func apply(to view: NSTextView) {
            let ink = NSColor(AcornColor.ink)
            var attrs = view.typingAttributes
            attrs[.font] = parent.font
            attrs[.foregroundColor] = ink
            view.typingAttributes = attrs
            let style = "\(parent.font)|\(AcornTheme.current)"
            guard style != lastStyle, !view.hasMarkedText() else { return }
            lastStyle = style
            view.font = parent.font
            view.textColor = ink
            view.insertionPointColor = NSColor(AcornColor.accent)
            if let storage = view.textStorage, storage.length > 0 {
                storage.addAttributes([.font: parent.font, .foregroundColor: ink], range: NSRange(location: 0, length: storage.length))
            }
        }
        private var lastStyle = ""

        func textDidChange(_ notification: Notification) {
            guard !updating, let view = notification.object as? NSTextView else { return }
            if before != nil { typedMeanwhile = true }
            if parent.text != view.string { parent.text = view.string }
            if parent.selection != view.selectedRange() { parent.selection = view.selectedRange() }
            view.enclosingScrollView?.invalidateIntrinsicContentSize()
            view.enclosingScrollView?.superview?.needsLayout = true
        }

        func textViewDidChangeSelection(_ notification: Notification) {
            guard !updating, let view = notification.object as? NSTextView, !view.hasMarkedText() else { return }
            let r = view.selectedRange()
            if parent.selection != r { parent.selection = r }
        }

        func paste(into view: ComposerNSTextView, from board: NSPasteboard) -> Bool {
            if let urls = board.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
                parent.onFiles(urls)
                return true
            }
            // A picture copied from a browser brings its address as text too:
            // the picture is what was meant. Text with a picture of itself
            // (Word, Keynote) stays text.
            if ComposerPasteboard.meansPicture(board), let png = ComposerPasteboard.png(from: board) {
                parent.onImage(png)
                return true
            }
            guard let string = board.string(forType: .string) else { return false }
            if let edit = ComposerEditing.pasteLink(in: view.string, selection: view.selectedRange(), pasted: string) {
                view.apply(edit)
                return true
            }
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

@MainActor
final class ComposerMeasure {
    private struct Key: Equatable {
        var text: String
        var font: NSFont
        var width: CGFloat
    }

    private let storage = NSTextStorage()
    private let manager = NSLayoutManager()
    private let container = NSTextContainer(size: .zero)
    private var key: Key?
    private var used: CGFloat = 0

    init() {
        container.lineFragmentPadding = 0
        manager.backgroundLayoutEnabled = false
        manager.addTextContainer(container)
        storage.addLayoutManager(manager)
    }

    func lineHeight(_ font: NSFont) -> CGFloat { manager.defaultLineHeight(for: font) }

    func height(of text: String, font: NSFont, width: CGFloat) -> CGFloat {
        let wanted = Key(text: text, font: font, width: width)
        guard wanted != key else { return used }
        key = wanted
        container.size = NSSize(width: width, height: .greatestFiniteMagnitude)
        storage.setAttributedString(NSAttributedString(string: text, attributes: [.font: font]))
        manager.ensureLayout(for: container)
        used = manager.usedRect(for: container).height
        return used
    }
}

@MainActor
public enum ComposerPasteboard {
    public static var current: NSPasteboard = .general

    static let imageTypes: [NSPasteboard.PasteboardType] = [.png, .tiff, NSPasteboard.PasteboardType("public.jpeg"),
                                                            NSPasteboard.PasteboardType("public.heic"), NSPasteboard.PasteboardType("com.compuserve.gif")]

    static func hasAttachment(_ board: NSPasteboard) -> Bool {
        board.availableType(from: imageTypes + [.fileURL]) != nil
    }

    static func meansPicture(_ board: NSPasteboard) -> Bool {
        guard board.availableType(from: imageTypes) != nil else { return false }
        let string = board.string(forType: .string) ?? ""
        return string.isEmpty || isAddressOnly(string)
    }

    static func png(from board: NSPasteboard) -> Data? {
        if let data = board.data(forType: .png) { return data }
        guard board.availableType(from: imageTypes) != nil, let image = NSImage(pasteboard: board),
              let tiff = image.tiffRepresentation else { return nil }
        return NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:])
    }

    static func isAddressOnly(_ s: String) -> Bool {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, !t.contains(where: \.isWhitespace), let url = URL(string: t), let scheme = url.scheme?.lowercased() else { return false }
        return ["http", "https", "file"].contains(scheme)
    }
}

final class ComposerNSTextView: NSTextView {
    weak var owner: ComposerTextView.Coordinator?

    override var acceptsFirstResponder: Bool { true }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil { owner?.parent.editor.enteredWindow() }
    }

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
            if key.shift { window?.selectPreviousKeyView(nil) } else { window?.selectNextKeyView(nil) }
            return true
        default:
            return false
        }
    }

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

    @objc func undo(_ sender: Any?) { owner?.parent.onUndoDictation() }

    nonisolated override func responds(to selector: Selector!) -> Bool {
        if selector == NSSelectorFromString("undo:"), Thread.isMainThread { return MainActor.assumeIsolated { owner?.before != nil } }
        return super.responds(to: selector)
    }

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

    private func fileURLs(_ info: NSDraggingInfo) -> [URL] {
        (info.draggingPasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL]) ?? []
    }

    private func hasPicture(_ info: NSDraggingInfo) -> Bool {
        owner?.parent.takesDroppedPictures == true && ComposerPasteboard.meansPicture(info.draggingPasteboard)
    }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
        if !fileURLs(sender).isEmpty || hasPicture(sender) {
            owner?.parent.onDropTargeted(true)
            return .copy
        }
        return super.draggingEntered(sender)
    }

    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        fileURLs(sender).isEmpty && !hasPicture(sender) ? super.draggingUpdated(sender) : .copy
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
        if hasPicture(sender), let png = ComposerPasteboard.png(from: sender.draggingPasteboard) {
            owner?.parent.onImage(png)
            return true
        }
        return super.performDragOperation(sender)
    }

    func cursorOnEdgeLine(first: Bool) -> Bool {
        let length = (string as NSString).length
        guard length > 0 else { return true }
        let r = selectedRange()
        return first ? lineTop(r.location) <= lineTop(0) + 0.5 : lineTop(NSMaxRange(r)) >= lineTop(length) - 0.5
    }

    private func lineTop(_ at: Int) -> CGFloat {
        guard let manager = layoutManager, let container = textContainer else { return 0 }
        manager.ensureLayout(for: container)
        let ns = string as NSString
        if at >= ns.length {
            if ns.length == 0 || ns.character(at: ns.length - 1) == 10 { return manager.extraLineFragmentRect.minY }
            return manager.lineFragmentRect(forGlyphAt: manager.glyphIndexForCharacter(at: ns.length - 1), effectiveRange: nil).minY
        }
        return manager.lineFragmentRect(forGlyphAt: manager.glyphIndexForCharacter(at: at), effectiveRange: nil).minY
    }

    override func setFrameSize(_ newSize: NSSize) {
        var size = newSize
        if let clip = enclosingScrollView?.contentView { size.height = max(size.height, clip.bounds.height) }
        super.setFrameSize(size)
    }

    override func doCommand(by selector: Selector) {
        if selector == #selector(cancelOperation(_:)) {
            nextResponder?.doCommand(by: selector)
            return
        }
        if let page = ThreadPage(selector), let own = enclosingScrollView, frame.height <= own.contentSize.height + 1 {
            owner?.parent.onPage(page)
            return
        }
        super.doCommand(by: selector)
    }
}
#endif
