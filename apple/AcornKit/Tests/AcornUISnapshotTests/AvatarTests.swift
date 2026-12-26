import AcornKit
import AcornTangram
import Foundation
import SwiftUI
import Testing
@testable import AcornUI

@Suite("Avatars")
struct AvatarTests {
    @Test func moodFollowsTheWork() {
        #expect(BlobMood(BotStatus(state: .working, doing: .reading)) == .reading)
        #expect(BlobMood(BotStatus(state: .thinking, doing: .writing)) == .writing)
        #expect(BlobMood(BotStatus(state: .working)) == .working)
        #expect(BlobMood(BotStatus(state: .working, doing: .unknown)) == .working)
        // What needs the user counts more than what the bot did before.
        #expect(BlobMood(BotStatus(state: .waitingApproval, doing: .reading)) == .waiting)
        #expect(BlobMood(BotStatus(state: .idle, doing: .reading)) == .idle)
    }

    @Test func oldAndNewAvatars() throws {
        let old = try JSONDecoder().decode(Avatar.self, from: Data(##"{"emoji":null,"colors":["#8FB8F2","#5168D8","#C7A6FF"],"seed":18}"##.utf8))
        #expect(old.shape == nil && old.figure == TangramShape.allCases[2])
        let new = try JSONDecoder().decode(Avatar.self, from: Data(##"{"colors":[],"seed":3,"shape":"whale"}"##.utf8))
        #expect(new.figure == .whale && new.look.colors.count == 3)
        // A shape from a newer server.
        #expect(Avatar(colors: [], seed: 0, shape: "dragon").figure == .fox)
        #expect(String(data: try JSONEncoder().encode(new), encoding: .utf8)!.contains("whale"))
    }
}

@Suite("Avatar pictures", .pictures)
struct AvatarPictures {
    @Test func pictures() async {
        await Snapshot.record("avatar-editor", size: CGSize(width: 420, height: 440)) {
            EditorHost(size: 132).padding(20)
        }
        await Snapshot.record("avatar-editor-narrow", size: CGSize(width: 330, height: 400)) {
            EditorHost(size: 110).frame(width: 290).padding(20)
        }
        let moods: [BlobMood] = [.idle, .thinking, .reading, .writing, .working, .waiting, .speaking, .sleeping, .error]
        await Snapshot.record("avatar-moods", size: CGSize(width: 640, height: 300)) {
            Grid(horizontalSpacing: 10, verticalSpacing: 10) {
                ForEach([18, 24, 30, 54, 72], id: \.self) { side in
                    GridRow {
                        ForEach(Array(moods.enumerated()), id: \.offset) { i, mood in
                            BlobView(avatar: Avatar(colors: AcornColor.blobPalettes[i], seed: i * 5, shape: TangramShape.allCases[i].rawValue), mood: mood, animated: false)
                                .frame(width: CGFloat(side), height: CGFloat(side))
                        }
                    }
                }
            }.padding()
        }
    }

    private struct EditorHost: View {
        var size: CGFloat
        @State private var avatar = Avatar(colors: AcornColor.blobPalettes[2], seed: 4, shape: "owl")
        var body: some View { BlobEditor(avatar: $avatar, size: size) }
    }
}
