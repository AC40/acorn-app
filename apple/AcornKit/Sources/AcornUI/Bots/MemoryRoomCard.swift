import SwiftUI

struct MemoryRoomCard: View {
    var botName: String
    var folder: MemoryFolder
    var onAsk: () -> Void

    static func isNeeded(_ folder: MemoryFolder) -> Bool { folder.isNearlyFull || folder.outOfSight > 0 }

    static func outOfSight(_ n: Int, botName: String) -> String {
        n == 1 ? String(localized: "\(botName) does not have 1 note in front of it all the time. It opens it when it needs it.")
            : String(localized: "\(botName) does not have \(n) notes in front of it all the time. It opens them when it needs them.")
    }

    static var request: String {
        String(localized: "Please tidy up your memory. Look through all files in /memories, also those that you do not see in front of you. Merge what belongs together, shorten long files and delete what is out of date, without losing a fact that still counts. Then tell me in a few lines what you changed.")
    }

    private var left: String { String(localized: "\(UsageText.left(ofUsed: folder.usedPart * 100)) left") }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            if folder.isNearlyFull {
                VStack(alignment: .leading, spacing: 5) {
                    HStack(alignment: .firstTextBaseline) {
                        Text("Room in the memory").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                        Spacer(minLength: Space.s)
                        Text(left).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                    }
                    LimitMeter(used: folder.usedPart)
                }
                .accessibilityElement(children: .combine)
            }
            if folder.outOfSight > 0 {
                Text(Self.outOfSight(folder.outOfSight, botName: botName))
                    .font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            }
            HStack(alignment: .firstTextBaseline, spacing: Space.m) {
                Text("\(botName) can merge and shorten its notes.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Space.s)
                Button("Ask \(botName)…", action: onAsk).buttonStyle(.acornSecondary(small: true)).lineLimit(1)
                    .accessibilityHint("Opens the chat with the message written; you send it")
            }
        }
        .groupRow(vertical: 12)
        .acornGroup()
    }
}
