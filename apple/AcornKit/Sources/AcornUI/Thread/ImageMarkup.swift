import CoreGraphics
import CoreText
import Foundation
import ImageIO
import SwiftUI
import UniformTypeIdentifiers

/// What was drawn on a picture, in order. Points are pixels of the whole
/// picture, from its top left corner, so a crop later moves nothing.
nonisolated struct ImageMarkup: Equatable, Sendable {
    enum Tool: String, CaseIterable, Identifiable, Sendable {
        case pen, arrow, box, text, crop
        var id: String { rawValue }
        var title: String {
            switch self {
            case .pen: String(localized: "Pen")
            case .arrow: String(localized: "Arrow")
            case .box: String(localized: "Box")
            case .text: String(localized: "Text")
            case .crop: String(localized: "Crop")
            }
        }
        var symbol: String {
            switch self {
            case .pen: "scribble"
            case .arrow: "arrow.up.right"
            case .box: "rectangle"
            case .text: "textformat"
            case .crop: "crop"
            }
        }
        /// What to do with it, under the picture.
        var hint: String {
            switch self {
            case .pen: String(localized: "Draw on the picture.")
            case .arrow: String(localized: "Drag from the start of the arrow to its point.")
            case .box: String(localized: "Drag from one corner to the other.")
            case .text: String(localized: "Press where the text goes, then type.")
            case .crop: String(localized: "Drag over the part to keep.")
            }
        }
        /// The key that picks it, as in other drawing apps.
        var key: KeyEquivalent {
            switch self {
            case .pen: "p"
            case .arrow: "a"
            case .box: "b"
            case .text: "t"
            case .crop: "c"
            }
        }
    }

    enum Ink: String, CaseIterable, Identifiable, Sendable {
        case red, yellow, green, blue, black, white
        var id: String { rawValue }
        var rgb: (CGFloat, CGFloat, CGFloat) {
            switch self {
            case .red: (0.91, 0.20, 0.17)
            case .yellow: (1.0, 0.80, 0.10)
            case .green: (0.16, 0.66, 0.34)
            case .blue: (0.11, 0.46, 0.93)
            case .black: (0.07, 0.07, 0.08)
            case .white: (1, 1, 1)
            }
        }
        var color: Color { Color(red: rgb.0, green: rgb.1, blue: rgb.2) }
        var cg: CGColor { CGColor(srgbRed: rgb.0, green: rgb.1, blue: rgb.2, alpha: 1) }
    }

    enum Shape: Equatable, Sendable {
        case pen([CGPoint])
        case arrow(CGPoint, CGPoint)
        case box(CGRect)
        /// The top left corner of the text.
        case text(String, CGPoint)
        case crop(CGRect)
    }

    struct Mark: Equatable, Sendable {
        var shape: Shape
        var ink: Ink = .red
        /// Line width in pixels; a text is `textScale` times as high.
        var width: CGFloat = 6
    }

    static let textScale: CGFloat = 6

    var size: CGSize
    private(set) var marks: [Mark] = []
    private(set) var undone: [Mark] = []

    init(size: CGSize) { self.size = size }

    /// The part of the picture that is kept.
    var visible: CGRect {
        for m in marks.reversed() { if case .crop(let r) = m.shape { return r } }
        return CGRect(origin: .zero, size: size)
    }

    var isEmpty: Bool { marks.isEmpty }
    var canRedo: Bool { !undone.isEmpty }

    mutating func add(_ mark: Mark) {
        var mark = mark
        switch mark.shape {
        case .crop(let r):
            let r = r.standardized.intersection(visible).integral.intersection(visible)
            // A slip of the hand is not a crop.
            guard !r.isNull, r.width >= 8, r.height >= 8 else { return }
            mark.shape = .crop(r)
        case .box(let r):
            guard r.standardized.width >= 2 || r.standardized.height >= 2 else { return }
            mark.shape = .box(r.standardized)
        case .arrow(let a, let b):
            guard hypot(b.x - a.x, b.y - a.y) >= 4 else { return }
        case .pen(let p):
            guard !p.isEmpty else { return }
        case .text(let t, let at):
            let t = t.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !t.isEmpty else { return }
            mark.shape = .text(t, at)
        }
        marks.append(mark)
        undone = []
    }

    mutating func undo() { if let m = marks.popLast() { undone.append(m) } }
    mutating func redo() { if let m = undone.popLast() { marks.append(m) } }

    // MARK: Drawing

    /// Draws a mark into a context whose origin is at the top left.
    static func draw(_ mark: Mark, in cg: CGContext) {
        cg.saveGState()
        defer { cg.restoreGState() }
        cg.setStrokeColor(mark.ink.cg)
        cg.setFillColor(mark.ink.cg)
        cg.setLineWidth(mark.width)
        cg.setLineCap(.round)
        cg.setLineJoin(.round)
        switch mark.shape {
        case .crop:
            break
        case .pen(let p):
            if p.count == 1 || p.allSatisfy({ $0 == p[0] }) {
                let r = mark.width / 2
                cg.fillEllipse(in: CGRect(x: p[0].x - r, y: p[0].y - r, width: mark.width, height: mark.width))
                return
            }
            cg.addPath(smooth(p))
            cg.strokePath()
        case .box(let r):
            cg.addPath(CGPath(roundedRect: r, cornerWidth: min(mark.width, r.width / 2), cornerHeight: min(mark.width, r.height / 2), transform: nil))
            cg.strokePath()
        case .arrow(let a, let b):
            let length = hypot(b.x - a.x, b.y - a.y)
            let angle = atan2(b.y - a.y, b.x - a.x)
            let head = min(max(mark.width * 4, 10), length * 0.6)
            // The line ends inside the head, so that its round end does not
            // stick out at the point.
            cg.move(to: a)
            cg.addLine(to: CGPoint(x: b.x - cos(angle) * head * 0.7, y: b.y - sin(angle) * head * 0.7))
            cg.strokePath()
            let spread = CGFloat.pi / 7
            cg.move(to: b)
            cg.addLine(to: CGPoint(x: b.x - cos(angle - spread) * head, y: b.y - sin(angle - spread) * head))
            cg.addLine(to: CGPoint(x: b.x - cos(angle + spread) * head, y: b.y - sin(angle + spread) * head))
            cg.closePath()
            cg.fillPath()
        case .text(let text, let at):
            let size = mark.width * textScale
            let font = CTFontCreateUIFontForLanguage(.emphasizedSystem, size, nil) ?? CTFontCreateWithName("Helvetica-Bold" as CFString, size, nil)
            var y = at.y + CTFontGetAscent(font)
            for part in text.components(separatedBy: "\n") {
                let line = CTLineCreateWithAttributedString(NSAttributedString(string: part, attributes: [
                    NSAttributedString.Key(kCTFontAttributeName as String): font,
                    NSAttributedString.Key(kCTForegroundColorAttributeName as String): mark.ink.cg,
                ]))
                // Glyphs are drawn upwards; this context counts downwards.
                cg.textMatrix = CGAffineTransform(scaleX: 1, y: -1)
                cg.textPosition = CGPoint(x: at.x, y: y)
                CTLineDraw(line, cg)
                y += CTFontGetAscent(font) + CTFontGetDescent(font) + CTFontGetLeading(font)
            }
        }
    }

    /// A path through the points, round where the hand changed direction.
    static func smooth(_ p: [CGPoint]) -> CGPath {
        let path = CGMutablePath()
        path.move(to: p[0])
        guard p.count > 2 else {
            for q in p.dropFirst() { path.addLine(to: q) }
            return path
        }
        for i in 1..<(p.count - 1) {
            path.addQuadCurve(to: CGPoint(x: (p[i].x + p[i + 1].x) / 2, y: (p[i].y + p[i + 1].y) / 2), control: p[i])
        }
        path.addLine(to: p[p.count - 1])
        return path
    }

    /// The finished picture, as large as the part that is kept.
    func render(on image: CGImage) -> CGImage? {
        let part = visible
        let w = Int(part.width), h = Int(part.height)
        guard w > 0, h > 0, let space = CGColorSpace(name: CGColorSpace.sRGB),
              let cg = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                                 bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        // The picture, drawn upwards, so that the kept part fills the page.
        cg.draw(image, in: CGRect(x: -part.minX, y: CGFloat(h) - size.height + part.minY, width: size.width, height: size.height))
        // From here the origin is the top left corner of the whole picture.
        cg.translateBy(x: -part.minX, y: CGFloat(h) + part.minY)
        cg.scaleBy(x: 1, y: -1)
        for m in marks { Self.draw(m, in: cg) }
        return cg.makeImage()
    }

    // MARK: Files

    /// Reads a picture the right way up, at most this large.
    static func decode(_ data: Data, maxSide: Int) -> CGImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxSide,
        ] as CFDictionary)
    }

    static func encode(_ image: CGImage, jpeg: Bool, quality: Double = 0.9) -> Data? {
        let data = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(data, (jpeg ? UTType.jpeg : .png).identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(dest, image, jpeg ? [kCGImageDestinationLossyCompressionQuality: quality] as CFDictionary : nil)
        return CGImageDestinationFinalize(dest) ? data as Data : nil
    }
}

// MARK: - The editor

/// Draws on a picture before it is sent: pen, arrow, box, text and crop.
struct ImageMarkupSheet: View {
    var file: DraftFile
    /// The new picture: name, type and bytes.
    var onDone: (String, String, Data) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var image: CGImage?
    @State private var markup = ImageMarkup(size: .zero)
    @State private var loadError: AcornError?
    @State private var saveError: AcornError?
    @State private var saving = false
    @AppStorage("markup.tool") private var tool: ImageMarkup.Tool = .arrow
    @AppStorage("markup.ink") private var ink: ImageMarkup.Ink = .red
    /// 0, 1 or 2: thin, medium, thick.
    @AppStorage("markup.width") private var weight = 1
    /// The mark under the finger or pointer.
    @State private var current: ImageMarkup.Mark?
    /// The text being typed and where it goes.
    @State private var typing: CGPoint?
    @State private var words = ""
    @FocusState private var typingFocused: Bool

    /// Larger pictures are made smaller: no model reads more than this.
    nonisolated static let maxSide = 4096

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            tools.padding(.horizontal, 16).padding(.vertical, 10)
            Divider()
            stage.padding(16).frame(maxWidth: .infinity, maxHeight: .infinity).background(AcornColor.sunken)
            Divider()
            HStack(spacing: 10) {
                Text(tool.hint).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                Spacer(minLength: 8)
                Button("Cancel") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Button("Done", action: save).buttonStyle(.acornPrimary(small: true)).keyboardShortcut(typing == nil ? .defaultAction : nil)
                    .disabled(image == nil || saving)
                    .accessibilityIdentifier("markup.done")
            }
            .padding(.horizontal, 16).padding(.vertical, 12)
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 940, height: 700, minWidth: 600, minHeight: 400)
        .task { await load() }
        #else
        NavigationStack {
            VStack(spacing: 10) {
                stage.padding(.horizontal, 12).frame(maxWidth: .infinity, maxHeight: .infinity)
                Text(tool.hint).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                tools.padding(.horizontal, 12).padding(.bottom, 8)
            }
            .background(AcornColor.canvas)
            .navigationTitle("Draw on Picture")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done", action: save).disabled(image == nil || saving).accessibilityIdentifier("markup.done")
                }
            }
        }
        // A swipe down would throw the drawing away.
        .interactiveDismissDisabled(!markup.isEmpty)
        .task { await load() }
        #endif
    }

    // MARK: Tools

    private var tools: some View {
        #if os(macOS)
        HStack(spacing: 14) { toolButtons; Divider().frame(height: 18); inks; widths; Spacer(minLength: 0); history }
        #else
        VStack(spacing: 10) {
            HStack { toolButtons; Spacer(minLength: 0); history }
            HStack { inks; Spacer(minLength: 0); widths }
        }
        #endif
    }

    #if os(macOS)
    private static let button: CGFloat = 28
    private static let dot: CGFloat = 18
    #else
    private static let button: CGFloat = 40
    private static let dot: CGFloat = 28
    #endif

    private var toolButtons: some View {
        HStack(spacing: 4) {
            ForEach(ImageMarkup.Tool.allCases) { t in
                Button { pick(t) } label: {
                    Image(systemName: t.symbol).foregroundStyle(tool == t ? AcornColor.accent : AcornColor.inkSecondary)
                }
                .buttonStyle(.acornIcon(size: Self.button))
                .background(tool == t ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                .keyboardShortcut(typing == nil ? KeyboardShortcut(t.key, modifiers: []) : nil)
                .help("\(t.title) (\(String(t.key.character).uppercased()))")
                .accessibilityLabel(t.title)
                .accessibilityAddTraits(tool == t ? .isSelected : [])
                .accessibilityIdentifier("markup.tool.\(t.rawValue)")
            }
        }
    }

    private var inks: some View {
        HStack(spacing: 6) {
            ForEach(ImageMarkup.Ink.allCases) { i in
                Button { ink = i } label: {
                    Circle().fill(i.color).frame(width: Self.dot - 4, height: Self.dot - 4)
                        .overlay { Color.clear.acornOutline(radius: Self.dot, stroke: AcornColor.hairlineStrong) }
                        .padding(2)
                        .overlay { if ink == i { Color.clear.acornOutline(radius: Self.dot, stroke: AcornColor.accent, lineWidth: 2).padding(-1.5) } }
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .help(i.title)
                .accessibilityLabel(i.title)
                .accessibilityAddTraits(ink == i ? .isSelected : [])
            }
        }
        .opacity(tool == .crop ? 0.35 : 1)
        .disabled(tool == .crop)
    }

    private var widths: some View {
        HStack(spacing: 2) {
            ForEach(0..<3, id: \.self) { w in
                Button { weight = w } label: {
                    Circle().fill(weight == w ? AcornColor.accent : AcornColor.inkSecondary).frame(width: 5 + CGFloat(w) * 4, height: 5 + CGFloat(w) * 4)
                }
                .buttonStyle(.acornIcon(size: Self.button - 4))
                .background(weight == w ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                .help([String(localized: "Thin"), String(localized: "Medium"), String(localized: "Thick")][w])
                .accessibilityLabel([String(localized: "Thin"), String(localized: "Medium"), String(localized: "Thick")][w])
                .accessibilityAddTraits(weight == w ? .isSelected : [])
            }
        }
        .opacity(tool == .crop ? 0.35 : 1)
        .disabled(tool == .crop)
    }

    private var history: some View {
        HStack(spacing: 2) {
            Button { undo() } label: { Image(systemName: "arrow.uturn.backward") }
                .disabled(markup.isEmpty && typing == nil)
                .keyboardShortcut("z", modifiers: .command)
                .help("Undo (⌘Z)")
                .accessibilityLabel("Undo")
                .accessibilityIdentifier("markup.undo")
                .opacity(markup.isEmpty && typing == nil ? 0.35 : 1)
            Button { markup.redo() } label: { Image(systemName: "arrow.uturn.forward") }
                .disabled(!markup.canRedo)
                .keyboardShortcut("z", modifiers: [.command, .shift])
                .help("Redo (⇧⌘Z)")
                .accessibilityLabel("Redo")
                .opacity(markup.canRedo ? 1 : 0.35)
        }
        .buttonStyle(.acornIcon(size: Self.button))
    }

    // MARK: The picture

    private var stage: some View {
        canvas.overlay(alignment: .bottom) {
            if let saveError {
                ErrorMessageView(saveError, retry: save).frame(maxWidth: 420).acornFloating(radius: Radius.m).padding(12)
            }
        }
        // Who draws on gets the picture under the message back.
        .onChange(of: markup) { saveError = nil }
    }

    private var canvas: some View {
        GeometryReader { g in
            if let image {
                let part = markup.visible
                let scale = min(g.size.width / part.width, g.size.height / part.height, 2)
                let shown = CGSize(width: part.width * scale, height: part.height * scale)
                ZStack(alignment: .topLeading) {
                    Image(decorative: image, scale: 1).resizable()
                        .frame(width: markup.size.width * scale, height: markup.size.height * scale)
                        .offset(x: -part.minX * scale, y: -part.minY * scale)
                    Canvas { context, _ in
                        context.withCGContext { cg in
                            cg.scaleBy(x: scale, y: scale)
                            cg.translateBy(x: -part.minX, y: -part.minY)
                            for m in markup.marks { ImageMarkup.draw(m, in: cg) }
                            if let current { ImageMarkup.draw(current, in: cg) }
                        }
                    }
                    if case .crop(let r)? = current?.shape { cropShade(r.standardized, part: part, scale: scale) }
                    if let typing { textField(at: typing, part: part, scale: scale) }
                }
                .frame(width: shown.width, height: shown.height, alignment: .topLeading)
                .clipped()
                .contentShape(Rectangle())
                .gesture(drawing(part: part, scale: scale))
                .position(x: g.size.width / 2, y: g.size.height / 2)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Picture \(file.name), \(markup.marks.count) changes")
            } else if let loadError {
                ErrorMessageView(loadError) { self.loadError = nil; Task { await load() } }.frame(maxWidth: 380).position(x: g.size.width / 2, y: g.size.height / 2)
            } else {
                ProgressView().position(x: g.size.width / 2, y: g.size.height / 2).accessibilityLabel("Loading the picture")
            }
        }
    }

    /// What the crop throws away is dark while the corner is dragged.
    private func cropShade(_ r: CGRect, part: CGRect, scale: CGFloat) -> some View {
        let keep = CGRect(x: (r.minX - part.minX) * scale, y: (r.minY - part.minY) * scale, width: r.width * scale, height: r.height * scale)
        return ZStack(alignment: .topLeading) {
            Path { p in
                p.addRect(CGRect(x: 0, y: 0, width: part.width * scale, height: part.height * scale))
                p.addRect(keep)
            }
            .fill(.black.opacity(0.5), style: FillStyle(eoFill: true))
            Color.clear.acornOutline(radius: 0, stroke: .white, lineWidth: 1.5)
                .frame(width: keep.width, height: keep.height).offset(x: keep.minX, y: keep.minY)
        }
        .allowsHitTesting(false)
    }

    private func textField(at p: CGPoint, part: CGRect, scale: CGFloat) -> some View {
        TextField("Text", text: $words)
            .textFieldStyle(.plain)
            .font(.system(size: max(9, width * ImageMarkup.textScale * scale), weight: .bold))
            .foregroundStyle(ink.color)
            .focused($typingFocused)
            .onSubmit(commitText)
            .fixedSize()
            .frame(minWidth: 60, alignment: .leading)
            .padding(.horizontal, 4)
            .acornOutline(radius: Radius.xs, stroke: AcornColor.accent, dash: [4, 3])
            .offset(x: (p.x - part.minX) * scale - 4, y: (p.y - part.minY) * scale)
            .accessibilityIdentifier("markup.text")
    }

    /// Line width in pixels: the same look on a small and a large picture.
    private var width: CGFloat { max(2, max(markup.visible.width, markup.visible.height) / 1000 * [3, 6, 11][min(max(weight, 0), 2)]) }

    private func drawing(part: CGRect, scale: CGFloat) -> some Gesture {
        DragGesture(minimumDistance: 0)
            .onChanged { v in
                func pixel(_ p: CGPoint) -> CGPoint {
                    CGPoint(x: min(max(p.x / scale, 0), part.width) + part.minX, y: min(max(p.y / scale, 0), part.height) + part.minY)
                }
                let a = pixel(v.startLocation), b = pixel(v.location)
                switch tool {
                case .pen:
                    if case .pen(var points)? = current?.shape {
                        if let last = points.last, hypot(last.x - b.x, last.y - b.y) * scale < 1.5 { return }
                        points.append(b)
                        current?.shape = .pen(points)
                    } else { current = mark(.pen([a])) }
                case .arrow: current = mark(.arrow(a, b))
                case .box: current = mark(.box(CGRect(x: a.x, y: a.y, width: b.x - a.x, height: b.y - a.y).standardized))
                case .crop: current = mark(.crop(CGRect(x: a.x, y: a.y, width: b.x - a.x, height: b.y - a.y).standardized))
                case .text: break
                }
            }
            .onEnded { v in
                if tool == .text {
                    commitText()
                    // The text's middle is where the pointer was.
                    typing = CGPoint(x: v.location.x / scale + part.minX, y: v.location.y / scale + part.minY - width * ImageMarkup.textScale * 0.6)
                    typingFocused = true
                    return
                }
                if let current { markup.add(current) }
                current = nil
            }
    }

    private func mark(_ s: ImageMarkup.Shape) -> ImageMarkup.Mark { ImageMarkup.Mark(shape: s, ink: ink, width: width) }

    // MARK: Actions

    private func pick(_ t: ImageMarkup.Tool) {
        commitText()
        tool = t
    }

    private func commitText() {
        if let typing { markup.add(mark(.text(words, typing))) }
        typing = nil
        words = ""
    }

    private func undo() {
        // Words still being typed become a mark first, so that redo brings them back.
        let blank = words.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        if typing != nil, blank { typing = nil; words = ""; return }
        commitText()
        markup.undo()
    }

    private func load() async {
        do {
            let data = try await store.bytes(of: file)
            guard let img = await Task.detached(operation: { ImageMarkup.decode(data, maxSide: Self.maxSide) }).value else {
                throw AcornError(code: "image", message: String(localized: "This picture can't be opened here."), hint: String(localized: "You can still send it as it is."))
            }
            markup = ImageMarkup(size: CGSize(width: img.width, height: img.height))
            image = img
        } catch { loadError = AcornError.from(error) }
    }

    private func save() {
        commitText()
        guard let image, !markup.isEmpty else { return dismiss() }
        saving = true
        saveError = nil
        let markup = markup
        let jpeg = file.mimeType == "image/jpeg"
        Task {
            let data = await Task.detached(priority: .userInitiated) { markup.render(on: image).flatMap { ImageMarkup.encode($0, jpeg: jpeg) } }.value
            saving = false
            guard let data else {
                saveError = AcornError(code: "image", message: String(localized: "Couldn't save the drawing."), hint: String(localized: "Your drawing is still here. Try again, or send the picture as it is."))
                return
            }
            // A HEIC or WebP becomes a PNG, so its name changes as well.
            let base = (file.name as NSString).deletingPathExtension
            let name = jpeg || file.mimeType == "image/png" ? file.name : base + ".png"
            onDone(name, jpeg ? "image/jpeg" : "image/png", data)
            dismiss()
        }
    }
}
