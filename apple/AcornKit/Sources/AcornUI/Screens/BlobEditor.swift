import AcornTangram
import SwiftUI

/// Pick a bot's avatar: its shape and its colors. The large one is alive: it
/// looks at the pointer, its tiles can be pulled out, and a tap makes them hop.
public struct BlobEditor: View {
    @Binding var avatar: Avatar
    var size: CGFloat

    public init(avatar: Binding<Avatar>, size: CGFloat = 132) {
        _avatar = avatar
        self.size = size
    }

    private let columns = Array(repeating: GridItem(.flexible(minimum: 28, maximum: 52), spacing: 4), count: 8)

    public var body: some View {
        VStack(spacing: 16) {
            BlobView(avatar: avatar, breathes: true, touch: true)
                .frame(width: size, height: size)
            LazyVGrid(columns: columns, spacing: 4) {
                ForEach(TangramShape.allCases, id: \.self) { shape in
                    choice(shape.name, selected: avatar.figure == shape) { avatar.shape = shape.rawValue } label: {
                        BlobView(avatar: Avatar(colors: avatar.colors, seed: avatar.seed, shape: shape.rawValue), animated: false)
                    }
                }
            }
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
                    avatar.shape = other.shape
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
