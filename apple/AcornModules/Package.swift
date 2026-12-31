// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "AcornModules",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        .library(name: "AcornWire", targets: ["AcornWire"]),
        .library(name: "AcornTangram", targets: ["AcornTangram"]),
        .library(name: "AcornBlob", targets: ["AcornBlob"]),
        .library(name: "AcornVoice", targets: ["AcornVoice"]),
        .library(name: "AcornSpeech", targets: ["AcornSpeech"]),
        .library(name: "AcornRecorder", targets: ["AcornRecorder"]),
        .library(name: "AcornComputer", targets: ["AcornComputer"]),
    ],
    dependencies: [
        .package(url: "https://github.com/livekit/client-sdk-swift.git", exact: "2.21.0"),
    ],
    targets: [
        .target(name: "AcornWire"),
        .target(name: "AcornBlob"),
        .target(name: "AcornTangram"),
        .executableTarget(name: "TangramBench", dependencies: ["AcornTangram"], path: "Tools/TangramBench"),
        .testTarget(name: "AcornTangramTests", dependencies: ["AcornTangram"]),
        .target(name: "AcornSpeech", dependencies: ["AcornWire"]),
        .executableTarget(name: "SpeechCheck", dependencies: ["AcornSpeech"], path: "Tools/SpeechCheck"),
        .testTarget(name: "AcornSpeechTests", dependencies: ["AcornSpeech"]),
        .target(name: "AcornRecorder", dependencies: ["AcornWire"]),
        .executableTarget(name: "RecorderCheck", dependencies: ["AcornRecorder"], path: "Tools/RecorderCheck"),
        .testTarget(name: "AcornRecorderTests", dependencies: ["AcornRecorder", "AcornWire"]),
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
        .executableTarget(name: "ComputerSelfTest", dependencies: ["AcornComputer"], path: "Tools/ComputerSelfTest"),
        .target(name: "Pictures", path: "Tests/Pictures"),
        .testTarget(name: "AcornVoiceTests", dependencies: ["AcornVoice", "AcornSpeech", "AcornTangram", "Pictures", .product(name: "LiveKit", package: "client-sdk-swift")]),
        .testTarget(name: "AcornComputerTests", dependencies: ["AcornComputer", "AcornBlob", "Pictures"]),
    ],
    swiftLanguageModes: [.v6]
)
