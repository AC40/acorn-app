import SwiftUI
import Testing
@testable import AcornUI

/// Pictures of the avatars, the mark and the app icons.
@Suite("Icon pictures", .pictures)
struct IconPictures {
    @Test func blobs() async {
        let palettes = AcornColor.blobPalettes
        let moods: [BlobMood] = [.idle, .thinking, .waiting, .speaking, .sleeping, .error]
        await Snapshot.record("blob-grid", size: CGSize(width: 720, height: 560)) {
            VStack(spacing: 18) {
                ForEach(0..<3, id: \.self) { row in
                    HStack(spacing: 18) {
                        ForEach(0..<6, id: \.self) { col in
                            let i = row * 6 + col
                            VStack(spacing: 6) {
                                BlobView(avatar: Avatar(colors: palettes[i % palettes.count], seed: i * 7919 + 3), mood: moods[col], audioLevel: 0.6, animated: false)
                                    .frame(width: 96, height: 96)
                                Text("\(moods[col])").font(.caption).foregroundStyle(AcornColor.inkSecondary)
                            }
                        }
                    }
                }
                HStack(spacing: 14) {
                    ForEach(0..<9, id: \.self) { i in
                        BlobView(avatar: Avatar(colors: palettes[i], seed: i * 31), animated: false).frame(width: 28, height: 28)
                    }
                }
            }
            .padding(24)
        }
    }

    @Test func mark() async {
        await Snapshot.record("mark", size: CGSize(width: 680, height: 300)) {
            HStack(spacing: 30) {
                AcornAppIcon(style: .iOS).frame(width: 180, height: 180).clipShape(RoundedRectangle(cornerRadius: 40, style: .continuous))
                AcornAppIcon(style: .macOS).frame(width: 200, height: 200)
                VStack(spacing: 14) {
                    AcornMark().frame(width: 110, height: 110)
                    HStack(spacing: 14) {
                        AcornMark(showsFace: false).frame(width: 72, height: 72)
                        AcornMark().frame(width: 40, height: 40)
                        AcornMark().frame(width: 22, height: 22)
                    }
                    #if os(macOS)
                    HStack(spacing: 14) {
                        Image(nsImage: AcornGlyph.plain)
                        Image(nsImage: AcornGlyph.waiting)
                        Image(nsImage: AcornGlyph.plain).resizable().frame(width: 54, height: 54)
                        Image(nsImage: AcornGlyph.waiting).resizable().frame(width: 54, height: 54)
                    }
                    .foregroundStyle(AcornColor.ink)
                    #endif
                }
            }
        }
    }

    @Test func appIconChoices() async {
        await Snapshot.record("app-icons", size: CGSize(width: 860, height: 660)) {
            VStack(spacing: 24) {
                LazyVGrid(columns: Array(repeating: GridItem(.flexible()), count: 3), spacing: 16) {
                    ForEach(AppIconChoice.allCases) { AcornAppIcon(style: .macOS, choice: $0).frame(width: 220, height: 220) }
                }
                AppIconPicker()
            }
            .padding(24)
        }
    }

    /// Writes the app icon PNGs (copied into Apps/Shared/Assets.xcassets/AppIcon.appiconset;
    /// the `icon-ios-<name>.png` ones into Apps/iOS/AppIcons.xcassets).
    @Test func appIcons() throws {
        func write(_ name: String, _ icon: AcornAppIcon, px: Int) throws {
            try Snapshot.save(#require(Snapshot.renderPure(icon, size: CGSize(width: px, height: px)), "\(name)"), as: "icons/" + name)
        }
        try write("icon-ios-1024", AcornAppIcon(style: .iOS), px: 1024)
        for choice in AppIconChoice.allCases where choice != .acorn {
            try write("icon-ios-\(choice.rawValue)", AcornAppIcon(style: .iOS, choice: choice), px: 1024)
        }
        for px in [16, 32, 64, 128, 256, 512, 1024] { try write("icon-mac-\(px)", AcornAppIcon(style: .macOS), px: px) }
    }
}

@Suite("App icon choices")
struct AppIconChoiceTests {
    @Test func theSavedNameFindsTheChoiceAgain() {
        #expect(Set(AppIconChoice.allCases.map(\.assetName)).count == AppIconChoice.allCases.count)
        for c in AppIconChoice.allCases { #expect(AppIconChoice(assetName: c.assetName) == c) }
        #expect(AppIconChoice(assetName: "gone") == .acorn)
    }
}
