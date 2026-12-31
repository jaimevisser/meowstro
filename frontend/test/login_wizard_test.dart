import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/login_wizard_logic.dart';

void main() {
  test('Provider parses methods and default', () {
    final p = ProviderInfo.fromJson({
      'id': 'claude', 'name': 'Claude Code', 'dev': false, 'installed': false, 'install_hint': 'npm i -g x',
      'methods': [
        {'id': 'api', 'name': 'API key'},
        {'id': 'oauth', 'name': 'Browser', 'default': true},
      ],
    });
    expect(p.installed, false);
    expect(p.installHint, 'npm i -g x');
    expect(p.defaultMethod!.id, 'oauth');
    expect(p.otherMethods.map((m) => m.id), ['api']);
    expect(ProviderInfo.fromJson({'id': 'z'}).defaultMethod, isNull);
  });

  test('Login parses actions', () {
    final l = Login.fromJson({'id': 'L', 'provider': 'claude', 'state': 'action', 'ws': '/ws/pty/L', 'action': {'type': 'open_url', 'url': 'https://a.b/c', 'paste': true, 'prompt': 'Code?'}});
    expect(l.action!.paste, true);
    expect(l.ws, '/ws/pty/L');
    expect(Login.fromJson({'id': 'x', 'state': 'done'}).terminal, true);
    expect(Login.fromJson({'id': 'x'}).action, isNull);
  });

  test('agy login (backend shape) asks for the pasted code', () {
    final v = wizardView(Login.fromJson({'id': 'L', 'provider': 'agy', 'state': 'action', 'action': {'type': 'open_url', 'url': 'https://accounts.google.com/x', 'paste': true, 'prompt': 'If the browser shows a code, paste it here'}}));
    expect(v.step, WizardStep.openUrl);
    expect(v.canPaste, true);
    expect(v.prompt, 'If the browser shows a code, paste it here');
  });

  test('grok login (backend shape) opens the link and finishes by itself', () {
    final v = wizardView(Login.fromJson({'id': 'L', 'provider': 'grok', 'state': 'action', 'action': {'type': 'open_url', 'url': 'https://cursor.com/api/auth/login?x=1', 'hint': 'Approve the sign-in in the browser; this finishes by itself.'}}));
    expect(v.step, WizardStep.openUrl);
    expect(v.canPaste, false);
  });

  test('wizardView maps states', () {
    WizardView v(Map<String, dynamic> j) => wizardView(Login.fromJson({'id': 'L', ...j}));
    expect(v({'state': 'starting'}).step, WizardStep.starting);
    expect(v({'state': 'verifying', 'step': 'Checking'}).text, 'Checking');
    final o = v({'state': 'action', 'action': {'type': 'open_url', 'url': 'u', 'paste': true}});
    expect(o.step, WizardStep.openUrl);
    expect(o.canPaste, true);
    final d = v({'state': 'action', 'action': {'type': 'device_code', 'url': 'https://github.com/login/device', 'code': 'AB-12'}});
    expect(d.step, WizardStep.deviceCode);
    expect(d.code, 'AB-12');
    expect(v({'state': 'action', 'action': {'type': 'paste_code', 'prompt': 'p'}}).canPaste, true);
    expect(v({'state': 'action', 'action': {'type': 'install', 'hint': 'brew'}}).text, 'brew');
    expect(v({'state': 'failed', 'error': 'bad'}).text, 'bad');
    expect(v({'state': 'done'}).step, WizardStep.done);
    expect(v({'state': 'cancelled'}).step, WizardStep.cancelled);
  });

  test('autoOpenKey only for url actions; stable per url', () {
    final a = Login.fromJson({'id': 'L', 'state': 'action', 'action': {'type': 'open_url', 'url': 'u'}});
    expect(autoOpenKey(a), autoOpenKey(a));
    expect(autoOpenKey(Login.fromJson({'id': 'L', 'state': 'verifying'})), isNull);
  });

  test('provider filtering, label, host', () {
    final ps = [const ProviderInfo(id: 'claude', name: 'Claude Code'), const ProviderInfo(id: 'fake', name: 'Fake', dev: true)];
    expect(visibleProviders(ps, showDev: false).map((p) => p.id), ['claude']);
    expect(visibleProviders(ps, showDev: true).length, 2);
    expect(defaultLabel(ps.first), 'Claude · personal');
    expect(hostOf('https://github.com/login/device'), 'github.com');
  });
}
