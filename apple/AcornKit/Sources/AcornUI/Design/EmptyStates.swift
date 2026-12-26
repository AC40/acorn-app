import AcornBlob
import AcornKit
import SwiftUI

struct EmptyStateView<Actions: View>: View {
    var symbol: String?
    var avatar: Avatar?
    var title: String
    var message: String
    var actions: Actions

    init(symbol: String? = nil, avatar: Avatar? = nil, title: String, message: String, @ViewBuilder actions: () -> Actions = { EmptyView() }) {
        self.symbol = symbol
        self.avatar = avatar
        self.title = title
        self.message = message
        self.actions = actions()
    }

    var body: some View {
        VStack(spacing: Space.m) {
            if let avatar {
                BlobView(avatar: avatar, mood: .idle).frame(width: 84, height: 84)
            } else if let symbol {
                Image(systemName: symbol)
                    .font(.system(size: 30, weight: .light))
                    .foregroundStyle(AcornColor.accent)
                    .frame(width: textScaled(64), height: textScaled(64))
                    .background(AcornColor.accentSoft, in: Circle())
            }
            Text(title).font(.acornDisplay(22)).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
            Text(message).font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center).frame(maxWidth: 360)
            actions.padding(.top, Space.xs)
        }
        .padding(Space.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The page of a new server, where nothing works before there is a bot.
struct FirstBotState: View {
    var symbol: String
    var message: String
    @Environment(AppModel.self) private var app

    var body: some View {
        let may = app.store?.maySetUp != false
        EmptyStateView(symbol: symbol, title: may ? String(localized: "First, make a bot") : String(localized: "No bots yet"), message: may ? message : String(localized: "Make one on a device that may do everything.")) {
            if may {
                Button { app.showsNewBot = true } label: { Label("Create a Bot", systemImage: "plus") }.buttonStyle(.acornPrimary(small: true))
            }
        }
        .frame(maxWidth: .infinity)
    }
}

/// Shimmering placeholder blocks while content loads.
struct SkeletonBlock: View {
    var width: CGFloat?
    var height: CGFloat = 12
    var radius: CGFloat = 5
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        RoundedRectangle(cornerRadius: radius, style: .continuous)
            .fill(AcornColor.hairline)
            .overlay { if !reduceMotion { SkeletonShimmer().clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous)) } }
            .frame(width: width, height: height)
            .accessibilityHidden(true)
    }
}

/// Placeholder rows for a list that is loading.
struct SkeletonRows: View {
    var count: Int = 5
    var avatar: Bool = true
    var body: some View {
        VStack(alignment: .leading, spacing: Space.l) {
            ForEach(0..<count, id: \.self) { i in
                HStack(spacing: Space.m) {
                    if avatar { SkeletonBlock(width: 32, height: 32, radius: 16) }
                    VStack(alignment: .leading, spacing: 6) {
                        SkeletonBlock(width: CGFloat(110 + (i * 37) % 60), height: 11)
                        SkeletonBlock(width: CGFloat(160 + (i * 53) % 90), height: 9)
                    }
                }
            }
        }
        .padding(Space.l)
        .accessibilityLabel("Loading")
    }
}
