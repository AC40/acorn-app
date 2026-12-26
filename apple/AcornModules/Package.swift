// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "AcornModules",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        // Any JSON value (used by AcornKit and AcornComputer).
        .library(name: "AcornWire", targets: ["AcornWire"]),
        // The seven tiles that represent a bot (used by AcornUI and both modules below).
        .library(name: "AcornTangram", targets: ["AcornTangram"]),
        // The text size that every module follows. The name is from the time
        // when the blob avatars lived here too.
        .library(name: "AcornBlob", targets: ["AcornBlob"]),
        // Voice mode over LiveKit (the server hears and speaks) + the full-screen view (iOS and macOS).
        .library(name: "AcornVoice", targets: ["AcornVoice"]),
        // Dictation, reading aloud, microphones and speakers (no LiveKit).
        .library(name: "AcornSpeech", targets: ["AcornSpeech"]),
        // Records calls (Mac) and talks in a room, with a live transcript (no AcornKit, no LiveKit).
        .library(name: "AcornRecorder", targets: ["AcornRecorder"]),
        // "Let bots use this Mac": action executor, permissions, safety overlay (macOS only).
        .library(name: "AcornComputer", targets: ["AcornComputer"]),
    ],
    dependencies: [
        // Voice mode talks to the server's voice worker through a LiveKit room.
        .package(url: "https://github.com/livekit/client-sdk-swift.git", exact: "2.21.0"),
    ],
    targets: [
        .target(name: "AcornWire"),
        .target(name: "AcornBlob"),
        .target(name: "AcornTangram"),
        // Pictures and the cost of the avatars, off screen (see main.swift).
        .executableTarget(name: "TangramBench", dependencies: ["AcornTangram"], path: "Tools/TangramBench"),
        .testTarget(name: "AcornTangramTests", dependencies: ["AcornTangram"]),
        .target(name: "AcornSpeech", dependencies: ["AcornWire"]),
        // Real runs of AcornSpeech without a microphone or a sound (see main.swift).
        .executableTarget(name: "SpeechCheck", dependencies: ["AcornSpeech"], path: "Tools/SpeechCheck"),
        .testTarget(name: "AcornSpeechTests", dependencies: ["AcornSpeech"]),
        .target(name: "AcornRecorder"),
        // Real runs of AcornRecorder from files, without a device or a sound (see main.swift).
        .executableTarget(name: "RecorderCheck", dependencies: ["AcornRecorder"], path: "Tools/RecorderCheck"),
        .testTarget(name: "AcornRecorderTests", dependencies: ["AcornRecorder"]),
        .target(
            name: "AcornVoice",
            dependencies: ["AcornBlob", "AcornTangram", "AcornSpeech", .product(name: "LiveKit", package: "client-sdk-swift")],
            linkerSettings: [
                .linkedFramework("AVFoundation"),
            ]
        ),
        .target(
            name: "AcornComputer",
            dependencies: ["AcornBlob", "AcornTangram", "AcornWire"],
            linkerSettings: [
                .linkedFramework("ScreenCaptureKit", .when(platforms: [.macOS])),
                .linkedFramework("ApplicationServices", .when(platforms: [.macOS])),
                .linkedFramework("Carbon", .when(platforms: [.macOS])),
            ]
        ),
        // Real-run check of computer-use background mode: `swift run ComputerSelfTest` (macOS).
        .executableTarget(name: "ComputerSelfTest", dependencies: ["AcornComputer"], path: "Tools/ComputerSelfTest"),
        // Pictures of views for the tests below.
        .target(name: "Pictures", path: "Tests/Pictures"),
        .testTarget(name: "AcornVoiceTests", dependencies: ["AcornVoice", "AcornSpeech", "AcornTangram", "Pictures", .product(name: "LiveKit", package: "client-sdk-swift")]),
        .testTarget(name: "AcornComputerTests", dependencies: ["AcornComputer", "AcornBlob", "Pictures"]),
    ],
    swiftLanguageModes: [.v6]
)
