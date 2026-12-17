import Cocoa
import FlutterMacOS

class MainFlutterWindow: NSWindow {
  override func awakeFromNib() {
    let flutterViewController = FlutterViewController()
    self.contentViewController = flutterViewController

    // Open big enough for the three-pane layout; later launches restore the user's size and position.
    self.minSize = NSSize(width: 900, height: 600)
    self.setContentSize(NSSize(width: 1280, height: 820))
    self.center()
    self.setFrameAutosaveName("MeowstroMainWindow")

    RegisterGeneratedPlugins(registry: flutterViewController)

    // Dock icon bounce for new hairballs (lib/state/dock_attention.dart). A critical request keeps bouncing until the app is activated.
    let dockChannel = FlutterMethodChannel(name: "meowstro/dock", binaryMessenger: flutterViewController.engine.binaryMessenger)
    dockChannel.setMethodCallHandler { call, result in
      switch call.method {
      case "isActive":
        result(NSApp.isActive)
      case "requestAttention":
        if !NSApp.isActive {
          NSApp.requestUserAttention(.criticalRequest)
        }
        result(nil)
      default:
        result(FlutterMethodNotImplemented)
      }
    }

    super.awakeFromNib()
  }
}
