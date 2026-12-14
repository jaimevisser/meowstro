import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/composer.dart';
import 'package:meowstro/ui/center/files_tab.dart';
import 'package:meowstro/ui/center/git_tab.dart';

GitCommit c(String id, [List<String> parents = const [], List<GitRef> refs = const []]) => GitCommit(id, id, parents, 'a', 0, 'msg $id', refs);

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  @override
  Future<List<TreeEntry>> projectTree(String id, {String path = '', String ref = ''}) async => path.isEmpty
      ? const [TreeEntry('src', 'src', 'dir', 0), TreeEntry('README.md', 'README.md', 'file', 5), TreeEntry('logo.png', 'logo.png', 'file', 9)]
      : const [TreeEntry('main.go', 'src/main.go', 'file', 12)];
  @override
  Future<ProjectFile> projectFile(String id, String path, {String ref = ''}) async => switch (path) {
        'logo.png' => const ProjectFile('logo.png', '', 9, true, false),
        'README.md' => const ProjectFile('README.md', '# Title here', 12, false, false),
        _ => const ProjectFile('src/main.go', 'package main', 12, false, true),
      };
  @override
  Future<GitGraph> gitGraph(String id, {int limit = 200}) async =>
      GitGraph('main', 'main', [c('m', ['a', 'b'], const [GitRef('main', 'branch'), GitRef('v1', 'tag')]), c('a', ['r']), c('b', ['r']), c('r')]);
  @override
  Future<List<Command>> commands({String? agent}) async => const [Command(name: '/help', description: 'help')];
}

Widget host(Widget child) => ProviderScope(
      overrides: [apiProvider.overrideWithValue(_Api()), agentsProvider.overrideWith((_) => const <Agent>[]), projectsProvider.overrideWith((_) => const <Project>[])],
      child: MaterialApp(home: Scaffold(body: child)),
    );

void main() {
  test('lane layout: a merge opens a second lane that closes again at the fork point', () {
    final rows = layoutGraph([c('m', ['a', 'b']), c('a', ['r']), c('b', ['r']), c('r')]);
    expect(rows.map((r) => r.lane), [0, 0, 1, 0]);
    expect(graphWidth(rows), 2);
    expect(rows.last.top, ['r']); // the second lane merged into the first one on the way down
    expect(rows[2].bottom, ['r']);
    expect(rows.last.bottom, isEmpty);
  });

  test('lane layout: a linear history stays in one lane', () {
    final rows = layoutGraph([c('c3', ['c2']), c('c2', ['c1']), c('c1')]);
    expect(rows.map((r) => r.lane), [0, 0, 0]);
    expect(graphWidth(rows), 1);
  });

  testWidgets('Files tab: lazy tree, text, markdown, binary and truncated files', (t) async {
    t.view.physicalSize = const Size(1200, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(host(const FilesTab('p1')));
    await t.pumpAndSettle();
    expect(find.text('src'), findsOneWidget);
    expect(find.text('main.go'), findsNothing); // folders load when expanded
    await t.tap(find.text('src'));
    await t.pumpAndSettle();
    await t.tap(find.text('main.go'));
    await t.pumpAndSettle();
    expect(find.textContaining('package main', findRichText: true), findsOneWidget);
    expect(find.textContaining('first 512 KiB'), findsOneWidget);
    await t.tap(find.text('logo.png'));
    await t.pumpAndSettle();
    expect(find.text('Binary file, 9 bytes'), findsOneWidget);
    await t.tap(find.text('README.md'));
    await t.pumpAndSettle();
    expect(find.textContaining('Title here', findRichText: true), findsOneWidget);
  });

  testWidgets('Git tab shows commits with branch and tag labels', (t) async {
    t.view.physicalSize = const Size(1200, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(host(const GitTab('p1')));
    await t.pumpAndSettle();
    expect(find.text('msg m'), findsOneWidget);
    expect(find.text('main'), findsOneWidget);
    expect(find.text('v1'), findsOneWidget);
  });

  testWidgets('typing / keeps focus in the chat input while the command list is open', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(host(Composer(agent: const Agent(id: 'a1', name: 'Biscuit'), onLocalNote: (_) {})));
    await t.pumpAndSettle();
    await t.tap(find.byType(TextField));
    await t.pump();
    final field = find.byType(TextField);
    final before = t.state(find.byType(EditableText)); // the very same editor must survive the popup appearing
    expect(Focus.of(t.element(field)).hasFocus, isTrue);
    await t.enterText(field, '/');
    await t.pumpAndSettle();
    expect(find.text('/help'), findsOneWidget); // popup is open
    expect(identical(t.state(find.byType(EditableText)), before), isTrue, reason: 'the text field was rebuilt, which drops focus on a real device');
    expect(t.widget<TextField>(field).focusNode!.hasFocus, isTrue);
    await t.sendKeyEvent(LogicalKeyboardKey.keyH);
    await t.pump();
    expect(t.widget<TextField>(field).focusNode!.hasFocus, isTrue);
    await t.pumpWidget(const SizedBox());
    await t.pump(const Duration(seconds: 2));
  });
}
