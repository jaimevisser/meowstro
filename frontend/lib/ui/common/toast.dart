
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

void toast(BuildContext context, String msg, {bool error = false, bool warn = false}) => toastOn(ScaffoldMessenger.maybeOf(context), msg, error: error, warn: warn);

/// Like [toast] on a messenger captured earlier: usable after an await even if the widget that asked has gone.
void toastOn(ScaffoldMessengerState? messenger, String msg, {bool error = false, bool warn = false}) {
  messenger
    ?..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(
      content: Text(msg, style: const TextStyle(color: C.text)),
      backgroundColor: error ? C.bad : warn ? C.warn : C.panel2,
      behavior: SnackBarBehavior.floating,
      width: 420,
    ));
}

/// Runs an async action, toasting errors. Returns true on success.
Future<bool> guarded(BuildContext context, Future<void> Function() f, {String? ok}) async {
  try {
    await f();
    if (ok != null && context.mounted) toast(context, ok);
    return true;
  } catch (e) {
    if (context.mounted) toast(context, '$e', error: true);
    return false;
  }
}
