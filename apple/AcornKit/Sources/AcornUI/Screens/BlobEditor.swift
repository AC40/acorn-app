import AcornTangram
import SwiftUI
import UniformTypeIdentifiers
#if os(iOS)
import PhotosUI
#endif

/// Pick a bot's avatar: its shape and its colors, a shape of your own, or a picture. The large one is alive: it
/// looks at the pointer, its tiles can be pulled out, and a tap makes them hop.
public struct BlobEditor: View {
    @Binding var avatar: Avatar
    var size: CGFloat
    /// Who draws a shape of the user's own; nil: nobody can yet.
    var maker: APIClient.ShapeMaker?
    /// The own shape or picture, also after the user looked at another shape.
    @State private var kept: Avatar?
    @State private var drawing = false
    @State private var picking = false
    @State private var error: AcornError?
    #if os(iOS)
    @State private var photo: PhotosPickerItem?
    #endif

    public init(avatar: Binding<Avatar>, size: CGFloat = 132, maker: APIClient.ShapeMaker? = nil) {
        _avatar = avatar
        self.size = size
        self.maker = maker
    }

    private let columns = Array(repeating: GridItem(.flexible(minimum: 28, maximum: 52), spacing: 4), count: 8)

    public var body: some View {
        VStack(spacing: 16) {
            BlobView(avatar: avatar, breathes: true, touch: true)
                .frame(width: size, height: size)
            LazyVGrid(columns: columns, spacing: 4) {
                ForEach(TangramShape.choices, id: \.self) { shape in
                    choice(shape.name, selected: !avatar.isOwn && avatar.figure == shape) { choose(shape.rawValue) } label: {
                        BlobView(avatar: Avatar(colors: avatar.colors, seed: avatar.seed, shape: shape.rawValue), animated: false)
                    }
                }
                own
            }
            FlowLayout(spacing: 8, alignment: .center) {
                if maker != nil {
                    Button { drawing = true } label: { label("Create Shape…", "sparkles") }
                        .buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("avatar.create")
                }
                Button { picking = true } label: { label("Choose Picture…", "photo") }
                    .buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("avatar.picture")
            }
            if avatar.picture != nil {
                Text("While the bot works, seven tiles in these colors show what it does.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            }
            if let error { ErrorMessageView(error).transition(.reveal) }
            LazyVGrid(columns: columns, spacing: 4) {
                ForEach(Array(AcornColor.blobPalettes.enumerated()), id: \.offset) { i, palette in
                    choice(String(localized: "Color theme \(i + 1)"), selected: palette.map { $0.lowercased() } == avatar.colors.map { $0.lowercased() }) { avatar.colors = palette } label: {
                        TangramSwatch(look: Avatar(colors: palette, seed: 0).look)
                    }
                }
            }
            HStack(spacing: 10) {
                Button {
                    Haptics.tap()
                    let other = Avatar.random()
                    choose(other.shape)
                    avatar.colors = other.colors
                } label: { Label("Surprise Me", systemImage: "shuffle").fixedSize() }
                    .buttonStyle(.acornSecondary(small: true))
                Spacer(minLength: 4)
                Text("Own color").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize()
                ColorPicker("Own color", selection: ownColor, supportsOpacity: false).labelsHidden()
                    #if os(macOS)
                    .controlSize(.small)
                    .frame(width: 34)
                    #endif
                    .help("The seven shades are made from this color")
            }
        }
        .frame(maxWidth: 440)
        .animation(Motion.standard, value: error)
        .onChange(of: avatar, initial: true) { if avatar.isOwn { kept = avatar } }
        .sheet(isPresented: $drawing) {
            if let maker {
                ShapeSheet(avatar: avatar, maker: maker) { shape in
                    avatar.ownShape = shape
                    avatar.picture = nil
                }
            }
        }
        .dropDestination(for: URL.self) { urls, _ in
            guard let url = urls.first(where: \.isFileURL) else { return false }
            take(url)
            return true
        }
        #if os(iOS)
        .photosPicker(isPresented: $picking, selection: $photo, matching: .images)
        .onChange(of: photo) {
            guard let photo else { return }
            self.photo = nil
            Task { await take(try? await photo.loadTransferable(type: Data.self)) }
        }
        #else
        .fileImporter(isPresented: $picking, allowedContentTypes: [.image]) { if case .success(let url) = $0 { take(url) } }
        #endif
    }

    private func choose(_ shape: String?) {
        avatar.shape = shape
        avatar.ownShape = nil
        avatar.picture = nil
    }

    /// The last place: what the user made, or the way to it.
    @ViewBuilder private var own: some View {
        if let kept {
            choice(String(localized: "Your own"), selected: avatar.isOwn) { (avatar.ownShape, avatar.picture) = (kept.ownShape, kept.picture) } label: {
                BlobView(avatar: Avatar(colors: avatar.colors, seed: avatar.seed, ownShape: kept.ownShape, picture: kept.picture), animated: false)
            }
        } else {
            choice(String(localized: "Make your own"), selected: false) { if maker != nil { drawing = true } else { picking = true } } label: {
                Image(systemName: "plus").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .acornOutline(radius: Radius.s, stroke: AcornColor.hairlineStrong, dash: [3, 3])
            }
        }
    }

    /// One button is as high as the other, whatever the height of its symbol.
    private func label(_ title: LocalizedStringKey, _ symbol: String) -> some View {
        Label { Text(title) } icon: { Image(systemName: symbol).frame(height: 12) }
    }

    private func take(_ url: URL) {
        Task {
            let data = await Task.detached {
                let open = url.startAccessingSecurityScopedResource()
                defer { if open { url.stopAccessingSecurityScopedResource() } }
                return try? Data(contentsOf: url)
            }.value
            await take(data)
        }
    }

    private func take(_ data: Data?) async {
        guard let made = await Task.detached(operation: { data.flatMap { AvatarPicture($0) } }).value else {
            error = AcornError(code: "picture", message: String(localized: "Couldn't read that picture."), hint: String(localized: "Choose another one."))
            return
        }
        error = nil
        avatar.ownShape = nil
        avatar.picture = made.jpeg
        avatar.colors = made.colors
    }

    private func choice(_ name: String, selected: Bool, pick: @escaping () -> Void, @ViewBuilder label: () -> some View) -> some View {
        Button {
            Haptics.selection()
            pick()
        } label: {
            label()
                .padding(5)
                .aspectRatio(1, contentMode: .fit)
                .background(selected ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                .acornOutline(radius: Radius.m, stroke: selected ? AcornColor.accent : .clear, lineWidth: 1.5)
                .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.m))
        .help(name)
        .accessibilityLabel(name)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    /// One color; the theme is made from it.
    private var ownColor: Binding<Color> {
        Binding(get: { Color(hex: avatar.hexColors[0]) }, set: { c in
            guard let picked = TangramColor(hex: c.hexString) else { return }
            avatar.colors = TangramColor.theme(from: picked).map(\.hex)
        })
    }
}

extension Color {
    /// `#RRGGBB` in sRGB.
    var hexString: String {
        let resolved = self.resolve(in: EnvironmentValues())
        let r = Int((max(0, min(1, resolved.red)) * 255).rounded())
        let g = Int((max(0, min(1, resolved.green)) * 255).rounded())
        let b = Int((max(0, min(1, resolved.blue)) * 255).rounded())
        return String(format: "#%02X%02X%02X", r, g, b)
    }
}

extension Avatar {
    /// A pleasant random avatar.
    public static func random() -> Avatar {
        Avatar(colors: AcornColor.blobPalettes.randomElement()!, seed: Int.random(in: 1...999_999), shape: TangramShape.allCases.randomElement()!.rawValue)
    }
}
