import AcornTangram
import SwiftUI

// A bot's avatar: seven tiles that form a figure and, while the bot works, a
// book, a pencil or a laptop. The drawing is in AcornModules/AcornTangram.
// The names here (BlobView, BlobMood, blobPalettes) are from the time of the
// first avatars, which were blobs.

/// What the avatar shows.
enum BlobMood: Hashable, Sendable {
    case idle
    case thinking
    case working
    case reading
    case writing
    case waiting
    case listening
    case speaking
    case error
    case sleeping

    /// The mood of a bot. While it is busy, the kind of its work counts.
    init(_ status: BotStatus) {
        self.init(status.state)
        guard self == .thinking || self == .working else { return }
        switch status.doing {
        case .reading: self = .reading
        case .writing: self = .writing
        case .computer: self = .working
        case .unknown, nil: break
        }
    }

    init(_ state: BotState) {
        switch state {
        case .idle: self = .idle
        case .thinking: self = .thinking
        case .working: self = .working
        case .waitingApproval: self = .waiting
        case .error: self = .error
        case .offline: self = .sleeping
        }
    }

    var tangram: TangramState {
        switch self {
        case .idle: .idle
        case .thinking: .thinking
        case .working: .computer
        case .reading: .reading
        case .writing: .writing
        case .waiting: .waiting
        case .listening: .listening
        case .speaking: .speaking
        case .error: .error
        case .sleeping: .asleep
        }
    }
}

/// A bot's avatar. It rests as a still picture, flies to its next figure when
/// the mood changes, and moves while the bot works; see `TangramView` for
/// what that costs. `audioLevel` (0…1) drives it in voice mode.
struct BlobView: View {
    var avatar: Avatar
    var mood: BlobMood = .idle
    var audioLevel: Double = 0
    /// False: a still picture that never moves.
    var animated: Bool = true
    /// Also moves at rest (blinks, a tail, a sail): for small windows where the bot is the subject.
    var breathes: Bool = false
    /// Looks at the pointer, and its tiles can be pulled out.
    var touch: Bool = false

    var body: some View {
        TangramView(look: avatar.look, state: mood.tangram, level: audioLevel, motion: !animated ? .still : breathes ? .lively : .calm, touch: touch)
    }
}

extension Avatar {
    /// The three colors (falls back to a palette picked by the seed).
    /// For views outside AcornUI (voice mode, computer overlay).
    public var paletteColors: [Color] { hexColors.map { Color(hex: $0) } }

    var hexColors: [String] {
        let fallback = AcornColor.blobPalettes[abs(seed) % AcornColor.blobPalettes.count]
        return (0..<3).map { $0 < colors.count ? colors[$0] : fallback[$0] }
    }

    var figure: TangramShape { TangramShape(named: shape) ?? TangramShape(seed: seed) }

    var look: TangramLook {
        TangramLook(shape: figure, colors: hexColors.map { TangramColor(hex: $0) ?? TangramColor(0.6, 0.6, 0.6) }, seed: seed, own: own)
    }

    /// The user's own shape or picture, for drawing.
    public var own: TangramOwn? { TangramOwn(shape: ownShape?.drawn, picture: picture) }
}

extension AvatarFigure {
    var drawn: TangramOwnShape? {
        TangramOwnShape(tiles: tiles.map { [$0.x, $0.y, $0.angle, $0.flip == true ? 1 : 0] }, order: order, eyes: eyes.map { ($0.tile, [$0.x, $0.y]) }, eyeSize: eyeSize,
                        talk: Self.moves(talk), life: Self.moves(life))
    }

    private static func moves(_ list: [Move]?) -> [(String, [Double])] { (list ?? []).map { ($0.tile, [$0.x, $0.y, $0.turn, $0.speed ?? 0]) } }
}

/// A bot's avatar with its status, sized for lists.
struct BotAvatar: View {
    var bot: Bot
    var size: CGFloat = 32
    var showsStatus: Bool = false

    var body: some View {
        BlobView(avatar: bot.avatar, mood: BlobMood(bot.status))
            .frame(width: size, height: size)
            .overlay(alignment: .bottomTrailing) {
                // A busy bot shows with its figure what it does.
                if showsStatus, bot.status.state != .idle, !bot.status.state.isBusy {
                    StatusDot(state: bot.status.state, size: max(7, size * 0.26))
                        .padding(1.5)
                        .background(Circle().fill(AcornColor.canvas))
                        .offset(x: 1, y: 1)
                }
            }
    }
}

/// A group's avatar: its members' avatars in a small stack (two or three,
/// the lead in front). The member answering now moves to the front.
struct GroupAvatar: View {
    var group: BotGroup
    var size: CGFloat = 32
    var showsStatus: Bool = false
    @Environment(AcornStore.self) private var store

    private var faces: [Bot] {
        var members = store.members(of: group)
        if let id = group.status.botId, let i = members.firstIndex(where: { $0.id == id }) { members.insert(members.remove(at: i), at: 0) }
        return Array(members.prefix(3))
    }

    var body: some View {
        let faces = faces
        let three = faces.count >= 3
        let blob = size * (three ? 0.56 : 0.66)
        // Back to front: the last face is drawn first.
        let spots: [CGPoint] = three
            ? [CGPoint(x: 0.5, y: 0.70), CGPoint(x: 0.27, y: 0.32), CGPoint(x: 0.73, y: 0.32)]
            : [CGPoint(x: 0.66, y: 0.66), CGPoint(x: 0.34, y: 0.34)]
        ZStack {
            ForEach(Array(faces.enumerated().reversed()), id: \.element.id) { i, bot in
                let busy = group.status.botId == bot.id && group.status.state.isBusy
                BlobView(avatar: bot.avatar, mood: busy ? BlobMood(group.status.botStatus) : .idle)
                    .frame(width: blob, height: blob)
                    .position(x: spots[min(i, spots.count - 1)].x * size, y: spots[min(i, spots.count - 1)].y * size)
            }
        }
        .frame(width: size, height: size)
        .overlay(alignment: .bottomTrailing) {
            if showsStatus, group.status.state != .idle {
                StatusDot(state: group.status.state, size: max(7, size * 0.26))
                    .padding(1.5)
                    .background(Circle().fill(AcornColor.canvas))
                    .offset(x: 1, y: 1)
            }
        }
        .accessibilityHidden(true)
    }
}
