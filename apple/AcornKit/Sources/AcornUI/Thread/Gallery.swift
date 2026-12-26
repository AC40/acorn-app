import AcornKit
import SwiftUI

/// One picture of a gallery: a file of the server, or a drawing made here.
struct GalleryPicture: Identifiable, Equatable {
    enum Content: Equatable {
        /// With the place where the bot has it (Show in Files).
        case file(AttachmentRef, FileSource?)
        case drawing(Drawing)
    }

    var id: String
    var name: String
    var content: Content

    init(_ file: AttachmentRef, source: FileSource? = nil) {
        id = file.id
        name = file.name
        content = .file(file, source)
    }

    init(id: String, name: String, drawing: Drawing) {
        self.id = id
        self.name = name
        content = .drawing(drawing)
    }

    var source: FileSource? {
        if case .file(_, let source) = content { source } else { nil }
    }

    /// All pictures of a thread, oldest first.
    static func all(in items: [Item]) -> [GalleryPicture] {
        var seen: Set<String> = []
        return items.flatMap { item -> [GalleryPicture] in
            switch item.payload {
            case .files(let d): d.files.filter(\.isImage).map { GalleryPicture($0.attachment, source: $0.source) }
            case .userMessage(let d): d.attachments.filter(\.isImage).map { GalleryPicture($0) }
            default: []
            }
        }
        .filter { seen.insert($0.id).inserted }
    }
}

extension AttachmentRef {
    /// Shown as a picture in the thread.
    var isImage: Bool { !url.isEmpty && SentFile(id: id, name: name, mimeType: mimeType, size: size, url: url).isImage }
}

extension View {
    /// The pictures large, over the window.
    func gallery(isPresented: Binding<Bool>, start: String? = nil, _ pictures: @escaping () -> [GalleryPicture]) -> some View {
        #if os(macOS)
        sheet(isPresented: isPresented) { GalleryView(pictures: pictures(), start: start) }
        #else
        fullScreenCover(isPresented: isPresented) { GalleryView(pictures: pictures(), start: start) }
        #endif
    }
}

/// Pictures one at a time: arrow keys or a swipe for the next one, pinch,
/// double-click or keys to zoom, save.
struct GalleryView: View {
    var pictures: [GalleryPicture]
    @State private var current: String
    #if os(macOS)
    @State private var zoom = GalleryZoom()
    #endif
    @Environment(\.dismiss) private var dismiss
    @Environment(AcornStore.self) private var store: AcornStore?
    @Environment(AppModel.self) private var app: AppModel?

    init(pictures: [GalleryPicture], start: String?) {
        self.pictures = pictures
        _current = State(initialValue: pictures.contains { $0.id == start } ? start! : pictures.first?.id ?? "")
    }

    private var index: Int { pictures.firstIndex { $0.id == current } ?? 0 }
    private var picture: GalleryPicture? { pictures.indices.contains(index) ? pictures[index] : nil }
    private var place: String { pictures.count > 1 ? String(localized: "\(index + 1) of \(pictures.count)") : "" }

    private func go(_ by: Int) {
        let next = index + by
        guard pictures.indices.contains(next) else { return }
        // Keys and buttons change at once; a swipe on the phone slides.
        current = pictures[next].id
        AccessibilityNotification.Announcement("\(pictures[next].name), \(next + 1) of \(pictures.count)").post()
    }

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(picture?.name ?? String(localized: "Picture")).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                    if !place.isEmpty { Text(place).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).monospacedDigit() }
                }
                Spacer(minLength: 12)
                HStack(spacing: 2) {
                    Button { zoom.step(1 / 1.5) } label: { Image(systemName: "minus.magnifyingglass") }.keyboardShortcut("-", modifiers: .command).help("Zoom out (⌘−)").accessibilityLabel("Zoom out")
                    Button { zoom.step(1.5) } label: { Image(systemName: "plus.magnifyingglass") }.keyboardShortcut("+", modifiers: .command).help("Zoom in (⌘+)").accessibilityLabel("Zoom in")
                    Button { zoom.reset() } label: { Image(systemName: "arrow.down.right.and.arrow.up.left") }.keyboardShortcut("0", modifiers: .command).help("Fit (⌘0)").accessibilityLabel("Fit the window")
                    if let source = picture?.source, source.fileRoot != nil, let app, app.store?.maySetUp != false {
                        Button { dismiss(); app.showInFiles(source) } label: { Image(systemName: "folder") }.help("Show in Files").accessibilityLabel("Show in Files")
                    }
                    Button(action: save) { Image(systemName: "square.and.arrow.down") }.keyboardShortcut("s", modifiers: .command).help("Save… (⌘S)").accessibilityLabel("Save the picture")
                }
                .buttonStyle(.acornIcon(size: 28))
                Button("Done") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 18).padding(.vertical, 11)
            Divider()
            ZStack {
                if let picture {
                    GalleryPage(picture: picture, zoom: zoom, onSwipe: go).id(picture.id)
                }
                if pictures.count > 1 {
                    HStack {
                        arrow("chevron.left", String(localized: "Previous picture"), -1, .leftArrow)
                        Spacer()
                        arrow("chevron.right", String(localized: "Next picture"), 1, .rightArrow)
                    }
                    .padding(.horizontal, 14)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(AcornColor.sunken)
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 1400, height: 1000, minWidth: 520, minHeight: 360)
        #else
        NavigationStack {
            TabView(selection: $current) {
                ForEach(pictures) { p in
                    GalleryPage(picture: p).tag(p.id)
                        .ignoresSafeArea()
                }
            }
            .tabViewStyle(.page(indexDisplayMode: .never))
            .ignoresSafeArea()
            .background(AcornColor.canvas)
            .navigationTitle(place.isEmpty ? (picture?.name ?? String(localized: "Picture")) : place)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .primaryAction) { Button("Share", systemImage: "square.and.arrow.up", action: save).accessibilityLabel("Save or share the picture") }
            }
        }
        #endif
    }

    #if os(macOS)
    private func arrow(_ symbol: String, _ label: String, _ by: Int, _ key: KeyEquivalent) -> some View {
        let there = pictures.indices.contains(index + by)
        return Button { go(by) } label: {
            Image(systemName: symbol).font(.system(size: 15, weight: .semibold)).foregroundStyle(AcornColor.ink)
                .frame(width: textScaled(38), height: textScaled(38)).acornFloating(in: Circle(), interactive: true).contentShape(Circle())
        }
        .buttonStyle(.plain)
        .keyboardShortcut(key, modifiers: [])
        .opacity(there ? 1 : 0)
        .disabled(!there)
        .help(label).accessibilityLabel(label)
    }
    #endif

    private func save() {
        guard let picture else { return }
        Task {
            do {
                switch picture.content {
                case .drawing(let drawing):
                    guard let png = drawing.png else { throw AcornError(code: "image", message: String(localized: "Couldn't make a picture of this drawing.")) }
                    try await FileExport.saveOrShare(FileExport.temporaryFile(png, name: picture.name))
                case .file(let file, _):
                    guard let store else { return }
                    try await FileExport.saveOrShare(FilePreviewLoader.load(attachment: file, api: store.api))
                }
            } catch { store?.report(error) }
        }
    }
}

#if os(macOS)
/// Lets the bar's buttons reach the picture on screen.
final class GalleryZoom {
    var step: (CGFloat) -> Void = { _ in }
    var reset: () -> Void = {}
}
#endif

private struct GalleryPage: View {
    var picture: GalleryPicture
    #if os(macOS)
    var zoom: GalleryZoom
    var onSwipe: (Int) -> Void
    #endif
    @Environment(AcornStore.self) private var store: AcornStore?
    @State private var image: CGImage?
    @State private var failed = false

    var body: some View {
        ZStack {
            if let image = shown {
                zoomable(image)
                    .accessibilityElement()
                    .accessibilityLabel("Picture \(picture.name)")
                    .accessibilityAddTraits(.isImage)
            } else if failed {
                VStack(spacing: 8) {
                    Image(systemName: "photo.badge.exclamationmark").font(.system(size: 26)).foregroundStyle(AcornColor.inkTertiary)
                    Text("This picture could not be loaded.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    Button("Try Again") { Task { await load() } }.buttonStyle(.acornSecondary(small: true))
                }
            } else {
                ProgressView().accessibilityLabel("Loading the picture")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await load() }
    }

    private var shown: CGImage? {
        if case .drawing(let drawing) = picture.content { drawing.image } else { image }
    }

    private func zoomable(_ image: CGImage) -> some View {
        #if os(macOS)
        ZoomImage(image: image, zoom: zoom, onSwipe: onSwipe)
        #else
        ZoomImage(image: image)
        #endif
    }

    private func load() async {
        guard case .file(let file, _) = picture.content, image == nil, let store else { return }
        failed = false
        // Larger than any screen; the file itself is what Save gives.
        image = await Pictures.load(file.url, maxPixel: 5000, api: store.api, keep: false)?.cg
        failed = image == nil && !Task.isCancelled
    }
}

// MARK: - Zooming

#if os(macOS)
private struct ZoomImage: NSViewRepresentable {
    var image: CGImage
    var zoom: GalleryZoom
    var onSwipe: (Int) -> Void

    func makeNSView(context: Context) -> ZoomScroll { ZoomScroll(image) }
    func updateNSView(_ v: ZoomScroll, context: Context) {
        v.onSwipe = onSwipe
        zoom.step = { [weak v] in v?.zoom(by: $0) }
        zoom.reset = { [weak v] in v?.fit(animated: true) }
    }
}

/// The picture fits the view; pinch, ⌘+ or a double-click makes it larger.
/// At that size two fingers sideways go to the next picture, larger they move it.
private final class ZoomScroll: NSScrollView {
    private final class Middle: NSClipView {
        override func constrainBoundsRect(_ proposed: NSRect) -> NSRect {
            var r = super.constrainBoundsRect(proposed)
            guard let d = documentView else { return r }
            if r.width > d.frame.width { r.origin.x = (d.frame.width - r.width) / 2 }
            if r.height > d.frame.height { r.origin.y = (d.frame.height - r.height) / 2 }
            return r
        }
    }

    var onSwipe: ((Int) -> Void)?
    private let picture = NSImageView()
    private var fits = true
    private var fitted: CGFloat = 1
    private var swiped: CGFloat = 0
    private var took = false

    init(_ image: CGImage) {
        super.init(frame: .zero)
        let size = CGSize(width: image.width, height: image.height)
        contentView = Middle()
        contentView.drawsBackground = false
        drawsBackground = false
        picture.image = NSImage(cgImage: image, size: size)
        picture.imageScaling = .scaleAxesIndependently
        picture.frame = CGRect(origin: .zero, size: size)
        documentView = picture
        allowsMagnification = true
        hasHorizontalScroller = true
        hasVerticalScroller = true
        autohidesScrollers = true
        scrollerStyle = .overlay
        setAccessibilityElement(false)
        NotificationCenter.default.addObserver(self, selector: #selector(pinched), name: NSScrollView.didEndLiveMagnifyNotification, object: self)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    @objc private func pinched() { fits = magnification <= fitted * 1.01 }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        guard newSize.width > 1, newSize.height > 1, picture.frame.width > 0 else { return }
        // Never larger than its own points at first: a small picture stays sharp.
        let own = 1 / max(window?.backingScaleFactor ?? 2, 1)
        fitted = min((newSize.width - 32) / picture.frame.width, (newSize.height - 32) / picture.frame.height, max(own, 0.5))
        minMagnification = min(fitted, 1) * 0.5
        maxMagnification = max(8, fitted * 8)
        if fits { fit(animated: false) }
    }

    func fit(animated: Bool) {
        fits = true
        set(fitted, animated: animated)
    }

    func zoom(by k: CGFloat) {
        let new = min(max(magnification * k, fitted), maxMagnification)
        fits = new <= fitted * 1.01
        set(new, animated: true)
    }

    private func set(_ m: CGFloat, animated: Bool) {
        let middle = CGPoint(x: contentView.bounds.midX, y: contentView.bounds.midY)
        let at = fits ? CGPoint(x: picture.frame.midX, y: picture.frame.midY) : middle
        (animated && !Motion.reduced ? animator() : self).setMagnification(m, centeredAt: at)
    }

    override func mouseDown(with event: NSEvent) {
        guard event.clickCount == 2 else { return super.mouseDown(with: event) }
        if fits {
            fits = false
            setMagnification(max(1, fitted * 2.5), centeredAt: contentView.convert(event.locationInWindow, from: nil))
        } else {
            fit(animated: true)
        }
    }

    override func scrollWheel(with event: NSEvent) {
        guard fits, event.hasPreciseScrollingDeltas else { return super.scrollWheel(with: event) }
        if event.phase == .began { swiped = 0; took = false }
        guard event.momentumPhase == [], !took else { return }
        if abs(event.scrollingDeltaX) > abs(event.scrollingDeltaY) { swiped += event.scrollingDeltaX }
        if abs(swiped) > 60 {
            took = true
            onSwipe?(swiped < 0 ? 1 : -1)
        }
    }
}
#else
private struct ZoomImage: UIViewRepresentable {
    var image: CGImage

    func makeUIView(context: Context) -> ZoomScroll { ZoomScroll(image) }
    func updateUIView(_ v: ZoomScroll, context: Context) {}
}

private final class ZoomScroll: UIScrollView, UIScrollViewDelegate {
    private let picture: UIImageView
    private var laidOut = CGSize.zero

    init(_ image: CGImage) {
        picture = UIImageView(image: UIImage(cgImage: image))
        super.init(frame: .zero)
        delegate = self
        picture.contentMode = .scaleAspectFit
        addSubview(picture)
        showsVerticalScrollIndicator = false
        showsHorizontalScrollIndicator = false
        contentInsetAdjustmentBehavior = .never
        minimumZoomScale = 1
        maximumZoomScale = 8
        let twice = UITapGestureRecognizer(target: self, action: #selector(tappedTwice(_:)))
        twice.numberOfTapsRequired = 2
        addGestureRecognizer(twice)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func layoutSubviews() {
        super.layoutSubviews()
        if bounds.size != laidOut, bounds.width > 0, let i = picture.image {
            laidOut = bounds.size
            zoomScale = 1
            let k = min(bounds.width / i.size.width, bounds.height / i.size.height)
            picture.frame = CGRect(x: 0, y: 0, width: i.size.width * k, height: i.size.height * k)
            contentSize = picture.frame.size
        }
        // In the middle while it is smaller than the screen.
        picture.center = CGPoint(x: max(contentSize.width, bounds.width) / 2, y: max(contentSize.height, bounds.height) / 2)
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { picture }

    @objc private func tappedTwice(_ g: UITapGestureRecognizer) {
        if zoomScale > 1.01 { return setZoomScale(1, animated: !Motion.reduced) }
        let p = g.location(in: picture), size = CGSize(width: bounds.width / 3, height: bounds.height / 3)
        zoom(to: CGRect(x: p.x - size.width / 2, y: p.y - size.height / 2, width: size.width, height: size.height), animated: !Motion.reduced)
    }
}
#endif

// MARK: - Pictures in a message

/// The user's own pictures, small, in the message they were sent with.
struct PictureStrip: View {
    var pictures: [AttachmentRef]

    var body: some View {
        if pictures.count == 1 {
            Thumbnail(file: pictures[0], size: nil)
        } else {
            FlowLayout(spacing: 6) {
                ForEach(pictures) { Thumbnail(file: $0, size: 116) }
            }
        }
    }
}

private struct Thumbnail: View {
    var file: AttachmentRef
    /// The side of a square; nil shows the whole picture.
    var size: CGFloat?
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var large = false

    var body: some View {
        Button(action: open) {
            Group {
                if let size {
                    Color.clear.frame(width: size, height: size)
                        .overlay { RemoteImage(url: file.url, api: store.api, maxPixel: 360).scaledToFill() }
                } else {
                    // Its height is known before it is loaded, or a usual one is
                    // kept: a picture that arrives must not move the thread.
                    RemoteImage(url: file.url, api: store.api, maxPixel: 780).frame(maxWidth: 260, maxHeight: 200)
                }
            }
            .acornClipped(radius: Radius.l)
            .contentShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        }
        .buttonStyle(.plain)
        .help(file.name)
        .accessibilityLabel("Picture \(file.name)")
        .accessibilityHint("Opens it large")
        .contextMenu {
            Button("Open", systemImage: "eye", action: open)
            #if os(macOS)
            Button("Save…", systemImage: "square.and.arrow.down", action: save)
            #else
            Button("Share…", systemImage: "square.and.arrow.up", action: save)
            #endif
        }
        .gallery(isPresented: $large) { [GalleryPicture(file)] }
    }

    private func open() { if focus?.showGallery(file.id) != true { large = true } }

    private func save() {
        Task { do { try await FileExport.saveOrShare(FilePreviewLoader.load(attachment: file, api: store.api)) } catch { store.report(error) } }
    }
}
