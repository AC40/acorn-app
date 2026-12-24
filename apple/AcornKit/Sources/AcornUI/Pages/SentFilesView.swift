import SwiftUI
import QuickLook

/// Files a bot sent into the thread: pictures inline, other files as cards
/// with Open, Save (Share on iPhone) and Show in Files.
struct SentFilesView: View {
    var item: Item
    var data: FilesData
    var bot: Bot
    @Environment(AcornStore.self) private var store

    private var images: [SentFile] { data.files.filter(\.isImage) }
    private var others: [SentFile] { data.files.filter { !$0.isImage } }

    var body: some View {
        BotRowFrame(bot: bot, showsAvatar: false) {
            VStack(alignment: .leading, spacing: 8) {
                if let caption = item.text, !caption.isEmpty {
                    MarkdownView(caption)
                }
                if !images.isEmpty {
                    SentImagesGrid(files: images)
                }
                ForEach(others) { f in
                    SentFileCard(file: f)
                }
            }
            .frame(maxWidth: 460, alignment: .leading)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(bot.name) sent \(data.files.count == 1 ? data.files[0].name : "\(data.files.count) files")")
    }
}

/// Pictures in one or two columns; a click opens the large view.
private struct SentImagesGrid: View {
    var files: [SentFile]

    var body: some View {
        if files.count == 1 {
            SentImage(file: files[0]).frame(maxWidth: 360, maxHeight: 360, alignment: .leading)
        } else {
            LazyVGrid(columns: [GridItem(.flexible(), spacing: 6), GridItem(.flexible(), spacing: 6)], spacing: 6) {
                ForEach(files) { f in
                    SentImage(file: f, square: true)
                }
            }
            .frame(maxWidth: 360)
        }
    }
}

private struct SentImage: View {
    var file: SentFile
    var square = false
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AppModel.self) private var app
    @State private var previewURL: URL?

    var body: some View {
        Button(action: open) {
            Group {
                if square {
                    Color.clear.aspectRatio(1, contentMode: .fit)
                        .overlay { RemoteImage(url: file.url, api: store.api).scaledToFill() }
                } else {
                    RemoteImage(url: file.url, api: store.api)
                }
            }
            .acornClipped()
            .contentShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        }
        .buttonStyle(.plain)
        .help(file.name)
        .accessibilityLabel("Picture \(file.name)")
        .accessibilityHint("Opens it large")
        .contextMenu { SentFileMenu(file: file, open: open) }
        .filePreview($previewURL)
    }

    private func open() {
        if focus?.showGallery(file.id) == true { return }
        Task {
            do { previewURL = try await FilePreviewLoader.load(attachment: file.attachment, api: store.api) } catch { store.report(error) }
        }
    }
}

/// A file that is not a picture: its kind, name and size, and what can be done with it.
private struct SentFileCard: View {
    var file: SentFile
    @Environment(AcornStore.self) private var store
    @State private var previewURL: URL?
    @State private var busy = false
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View {
        HStack(spacing: 10) {
            Button(action: open) {
                HStack(spacing: 10) {
                    SymbolTile(FileIcon.symbol(name: file.name, mime: file.mimeType, isDir: false), tint: AcornColor.accent, size: 34, ground: AcornColor.accentSoft)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(file.name).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                        Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                    }
                    Spacer(minLength: 4)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Open \(file.name)")
            if busy {
                ProgressView().controlSize(.small)
            }
            Menu {
                SentFileMenu(file: file, open: open)
            } label: {
                Image(systemName: "ellipsis").font(.system(size: 12, weight: .semibold))
                    .frame(width: 26, height: 26).contentShape(Rectangle())
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
            .foregroundStyle(AcornColor.inkSecondary)
            .accessibilityLabel("More for \(file.name)")
        }
        .padding(.leading, 8).padding(.trailing, 6).padding(.vertical, 7)
        .acornSurface()
        .contextMenu { SentFileMenu(file: file, open: open) }
        .filePreview($previewURL)
    }

    private var detail: String {
        let kind = (file.name as NSString).pathExtension.uppercased()
        let size = ByteCountFormatter.string(fromByteCount: Int64(file.size), countStyle: .file)
        return kind.isEmpty ? size : "\(kind) · \(size)"
    }

    private func open() {
        // Text opens with line numbers, so that lines can be quoted.
        if let focus, let source = file.source, let root = source.fileRoot, TextFiles.isText(name: file.name, mime: file.mimeType, size: file.size) {
            focus.openFile = FileReading(root: root, path: source.path, name: file.name)
            return
        }
        busy = true
        Task {
            defer { busy = false }
            do { previewURL = try await FilePreviewLoader.load(attachment: file.attachment, api: store.api) } catch { store.report(error) }
        }
    }
}

/// Open, Save or Share, Show in Files.
private struct SentFileMenu: View {
    var file: SentFile
    var open: () -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        Button("Open", systemImage: "eye", action: open)
        #if os(macOS)
        Button("Save…", systemImage: "square.and.arrow.down") { export() }
        #else
        Button("Share…", systemImage: "square.and.arrow.up") { export() }
        #endif
        if let source = file.source, source.fileRoot != nil {
            Button("Show in Files", systemImage: "folder") { app.showInFiles(source) }
        }
    }

    private func export() {
        Task {
            do {
                let url = try await FilePreviewLoader.load(attachment: file.attachment, api: store.api)
                FileExport.saveOrShare(url)
            } catch { store.report(error) }
        }
    }
}
