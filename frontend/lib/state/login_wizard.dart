import 'package:meowstro/models/models.dart';

/// UI step derived from a [Login]. Pure logic so it is testable without widgets.
enum WizardStep { starting, openUrl, deviceCode, pasteCode, install, verifying, done, failed, cancelled }

class WizardView {
  final WizardStep step;
  final String text; // step text / error / hint
  final String url, code, prompt;
  final bool canPaste;
  const WizardView(this.step, {this.text = '', this.url = '', this.code = '', this.prompt = '', this.canPaste = false});
}

WizardView wizardView(Login l) {
  switch (l.state) {
    case 'done':
      return WizardView(WizardStep.done, text: l.message);
    case 'failed':
      return WizardView(WizardStep.failed, text: l.error.isNotEmpty ? l.error : (l.message.isNotEmpty ? l.message : 'Login failed'));
    case 'cancelled':
      return const WizardView(WizardStep.cancelled, text: 'Cancelled');
    case 'verifying':
      return WizardView(WizardStep.verifying, text: l.step.isNotEmpty ? l.step : 'Verifying...');
    case 'action':
      final a = l.action;
      if (a != null) {
        switch (a.type) {
          case 'open_url':
            return WizardView(WizardStep.openUrl, url: a.url, canPaste: a.paste, prompt: a.prompt.isNotEmpty ? a.prompt : 'Paste the code shown in the browser');
          case 'device_code':
            return WizardView(WizardStep.deviceCode, url: a.url, code: a.code);
          case 'paste_code':
            return WizardView(WizardStep.pasteCode, canPaste: true, prompt: a.prompt.isNotEmpty ? a.prompt : 'Paste the code');
          case 'install':
            return WizardView(WizardStep.install, text: a.hint);
        }
      }
      return WizardView(WizardStep.starting, text: l.step);
    default:
      return WizardView(WizardStep.starting, text: l.step.isNotEmpty ? l.step : 'Starting...');
  }
}

/// Key identifying an action that should auto-open a browser exactly once.
String? autoOpenKey(Login l) {
  final v = wizardView(l);
  if ((v.step == WizardStep.openUrl || v.step == WizardStep.deviceCode) && v.url.isNotEmpty) return '${l.id}|${v.url}';
  return null;
}

/// Providers visible in step 1.
List<ProviderInfo> visibleProviders(List<ProviderInfo> all, {required bool showDev}) => all.where((p) => showDev || !p.dev).toList();

/// Default label like "Claude · personal".
String defaultLabel(ProviderInfo p) => '${p.name.split(' ').first} · personal';

String hostOf(String url) => Uri.tryParse(url)?.host ?? url;
