import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/center/files/files_helpers.dart';
import 'package:meowstro/ui/center/files/files_tab.dart';
import 'package:meowstro/ui/center/git/graph_layout.dart';
import 'package:meowstro/ui/center/git/git_tab.dart';

final calls = <String>[];

GitCommit c(String id, [List<String> parents = const [], List<GitRef> refs = const []]) => GitCommit(id, id, parents, 'a', 0, 'msg $id', refs);

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  @override
  Future<List<TreeEntry>> projectTree(String id, {String path = '', String ref = ''}) async {
    calls.add('tree:$ref:$path');
    return _tree(path);
  }

  List<TreeEntry> _tree(String path) => path.isEmpty
      ? const [TreeEntry('src', 'src', 'dir', 0), TreeEntry('README.md', 'README.md', 'file', 5), TreeEntry('logo.png', 'logo.png', 'file', 9)]
      : const [TreeEntry('main.go', 'src/main.go', 'file', 12)];
  @override
  Future<ProjectFile> projectFile(String id, String path, {String ref = ''}) async {
    calls.add('file:$ref:$path');
    if (ref == 'v1' && path == 'README.md') throw ApiException('gone', status: 404);
    return _file(path);
  }

  ProjectFile _file(String path) => switch (path) {
        'logo.png' => const ProjectFile('logo.png', '', 9, true, false),
        'README.md' => const ProjectFile('README.md', '# Title here', 12, false, false),
        'src/main.go' => ProjectFile('src/main.go', 'package main\n${List.generate(60, (i) => 'line ${i + 2}').join('\n')}', 12, false, true),
        _ => const ProjectFile('x', '', 0, false, false),
      };
  @override
  Future<GitRefs> gitRefs(String id) async => const GitRefs('main', 'main', [BranchInfo('main', 'aaa', 1, true), BranchInfo('feat/x', 'bbb', 1, false)], [BranchInfo('v1', 'ccc', 1, false)]);
  @override
  Future<ProjectSearchResult> projectSearch(String id, String q, {String mode = 'files', String ref = '', int limit = 100}) async {
    calls.add('search:$mode:$ref:$q');
    return mode == 'files'
        ? const ProjectSearchResult([ProjectHit('src/main.go')], false)
        : const ProjectSearchResult([ProjectHit('src/main.go', line: 40, text: '  line 40 here')], true);
  }

  @override
  Future<CommitDetail> commitDetail(String id, String sha) async =>
      CommitDetail('abcdef01', 'abcdef0', const ['a1', 'b1'], 'Ann', 0, 'merge subject', 'long body', const [CommitFile('src/main.go', 'M', 3, 1, false), CommitFile('logo.png', 'A', 0, 0, true)]);
  @override
  Future<CommitDiff> commitDiff(String id, String sha, {String path = ''}) async => CommitDiff(path, '@@ -1 +1 @@\n-old line\n+new line', true);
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

  testWidgets('ref picker: switching reloads the tree and an open file that is missing says so', (t) async {
    t.view.physicalSize = const Size(1300, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    calls.clear();
    await t.pumpWidget(host(const FilesTab('p1')));
    await t.pumpAndSettle();
    await t.tap(find.text('README.md'));
    await t.pumpAndSettle();
    expect(find.textContaining('Title here', findRichText: true), findsOneWidget);
    expect(find.text('main'), findsOneWidget); // default branch shown in the header
    await t.tap(find.text('main'));
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField).last, 'v');
    await t.pumpAndSettle();
    expect(find.text('feat/x'), findsNothing); // filter
    await t.tap(find.text('v1'));
    await t.pumpAndSettle();
    expect(calls, containsAll(['tree:v1:', 'file:v1:README.md']));
    expect(find.text('Not on this ref.'), findsOneWidget);
    expect(find.text('v1'), findsOneWidget);
  });

  testWidgets('search: debounced, replaces the tree, content hit opens the file at its line', (t) async {
    t.view.physicalSize = const Size(1300, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    calls.clear();
    await t.pumpWidget(host(const FilesTab('p1')));
    await t.pumpAndSettle();
    final box = find.widgetWithText(TextField, '').first;
    await t.enterText(find.byType(TextField).first, 'ma');
    await t.enterText(find.byType(TextField).first, 'main');
    await t.pump(const Duration(milliseconds: 100));
    expect(calls.where((c) => c.startsWith('search')), isEmpty); // still debouncing
    await t.pump(const Duration(milliseconds: 300));
    await t.pumpAndSettle();
    expect(calls.where((c) => c.startsWith('search')), ['search:files::main']); // one request for the last text
    expect(find.text('README.md'), findsNothing); // results replaced the tree
    expect(find.textContaining('main.go', findRichText: true), findsWidgets);
    await t.tap(find.text('Contents'));
    await t.pumpAndSettle();
    expect(calls.last, 'search:content::main');
    expect(find.text('More results, refine your search.'), findsOneWidget);
    await t.tap(find.text('src/main.go:40'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('hit-line')), findsOneWidget); // scrolled to and highlighted
    // clearing the query brings the tree back; an empty query is never sent
    await t.enterText(find.byType(TextField).first, '');
    await t.pumpAndSettle(const Duration(milliseconds: 400));
    expect(calls.where((c) => c.startsWith('search')).length, 2);
    expect(find.text('README.md'), findsOneWidget);
    expect(box, findsWidgets);
  });

  testWidgets('commit panel: message, parents, files with counts, diff, browse at commit', (t) async {
    t.view.physicalSize = const Size(1500, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    late ProviderContainer pc;
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(_Api()), agentsProvider.overrideWith((_) => const <Agent>[]), projectsProvider.overrideWith((_) => const <Project>[])],
      child: MaterialApp(home: Scaffold(body: Consumer(builder: (c, ref, _) {
        pc = ProviderScope.containerOf(c);
        return const GitTab('p1');
      }))),
    ));
    await t.pumpAndSettle();
    await t.tap(find.text('msg m'));
    await t.pumpAndSettle();
    expect(find.text('merge subject'), findsOneWidget);
    expect(find.text('long body'), findsOneWidget);
    expect(find.textContaining('first parent'), findsOneWidget); // merge note
    expect(find.text('+3'), findsOneWidget);
    expect(find.text('binary'), findsOneWidget);
    await t.tap(find.text('src/main.go'));
    await t.pumpAndSettle();
    expect(find.text('+new line'), findsOneWidget);
    expect(find.text('-old line'), findsOneWidget);
    expect(find.text('The diff is cut at 1 MiB.'), findsOneWidget);
    await t.tap(find.text('Browse files at this commit'));
    await t.pump();
    expect(pc.read(filesRefProvider('p1')), 'abcdef01');
    expect(pc.read(selectionProvider).view, AppView.projectFiles);
    expect(refLabel('abcdef01', null), 'abcdef0 (detached)');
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
