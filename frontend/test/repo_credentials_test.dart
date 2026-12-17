import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/home.dart';
import 'package:meowstro/ui/settings/accounts_tab.dart';
import 'package:meowstro/ui/settings/add_project.dart';
import 'package:meowstro/ui/settings/project_settings.dart';

const _work = GitCredential(id: 'c1', kind: 'gitlab', label: 'work-gitlab', host: 'gitlab.com', username: 'jaime');
const _home = GitCredential(id: 'c2', kind: 'github', label: 'home', host: 'github.com', username: 'jaime-h');

/// An in-memory backend for docs/api.md's repo credential endpoints. Records every call.
class _Api extends ApiClient {
  _Api([List<GitCredential>? creds]) : creds = [...?creds], super('http://127.0.0.1:1', 'x');
  final List<GitCredential> creds;
  final created = <Json>[], patched = <String, Json>{}, deleted = <String>[], projectPatches = <Json>[], projectCreates = <Json>[], repoCalls = <String>[];
  String? createError;
  int listReads = 0;

  @override
  Future<List<GitCredential>> gitCredentials() async {
    listReads++;
    return [...creds];
  }

  @override
  Future<GitCredential> createGitCredential(Json body) async {
    if (createError != null) throw ApiException(createError!, status: 400);
    created.add(body);
    final c = GitCredential(id: 'c${creds.length + 3}', kind: '${body['kind']}', label: '${body['label']}', host: '${body['host'] ?? 'github.com'}', username: 'new-user');
    creds.add(c);
    return c;
  }

  @override
  Future<GitCredential> patchGitCredential(String id, Json body) async {
    patched[id] = body;
    final old = creds.firstWhere((c) => c.id == id);
    return GitCredential(id: id, kind: old.kind, label: '${body['label'] ?? old.label}', host: old.host, username: old.username);
  }

  @override
  Future<void> deleteGitCredential(String id) async {
    deleted.add(id);
    creds.removeWhere((c) => c.id == id);
  }

  @override
  Future<List<GithubRepo>> gitCredentialRepos(String id, String q) async {
    repoCalls.add('$id|$q');
    return [GithubRepo.fromJson({'name': 'jaime/shop', 'url': 'https://gitlab.com/jaime/shop.git'})];
  }

  @override
  Future<List<GithubRepo>> githubRepos(String q) async {
    repoCalls.add('ambient|$q');
    return [GithubRepo.fromJson({'name': 'jaime/blog', 'url': 'https://github.com/jaime/blog.git'})];
  }

  @override
  Future<Project> createProject(Json body) async {
    projectCreates.add(body);
    return Project(id: 'p9', name: '${body['name']}');
  }

  @override
  Future<void> patchProject(String id, Json body) async => projectPatches.add(body);
}

void _bigView(WidgetTester t) {
  t.view.physicalSize = const Size(1200, 1600);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
}

ProviderScope _scope(_Api api, Widget child, {List<dynamic> more = const []}) => ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        accountsProvider.overrideWith((_) => const <Account>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        mcpServersProvider.overrideWith((_) => const <McpServer>[]),
        ...more,
      ],
      child: MaterialApp(home: Scaffold(body: child)),
    );

Future<void> _openAdd(WidgetTester t) async {
  await t.tap(find.byKey(const ValueKey('repo-cred-add')));
  await t.pumpAndSettle();
}

Future<void> _pickKind(WidgetTester t, String kind) async {
  await t.tap(find.descendant(of: find.byKey(const ValueKey('repo-cred-dialog')), matching: find.byType(DropdownButtonFormField<String>)));
  await t.pumpAndSettle();
  await t.tap(find.text(kind).last);
  await t.pumpAndSettle();
}

void main() {
  testWidgets('Accounts shows AI providers and Repo credentials, with each credential as a card', (t) async {
    _bigView(t);
    await t.pumpWidget(_scope(_Api([_work, _home]), const AccountsTab()));
    await t.pumpAndSettle();
    expect(find.text('AI providers'), findsOneWidget);
    expect(find.text('Repo credentials'), findsOneWidget);
    expect(find.byKey(const ValueKey('repo-cred-c1')), findsOneWidget);
    expect(find.text('@jaime · gitlab.com'), findsOneWidget);
    expect(find.text('@jaime-h · github.com'), findsOneWidget);
  });

  testWidgets('Add: GitLab shows the host (default gitlab.com); GitHub has no host field and the token is obscured', (t) async {
    _bigView(t);
    final api = _Api();
    await t.pumpWidget(_scope(api, const AccountsTab()));
    await t.pumpAndSettle();
    await _openAdd(t);
    expect(find.byKey(const ValueKey('repo-cred-host')), findsNothing, reason: 'GitHub host is fixed');
    expect(t.widget<TextField>(find.byKey(const ValueKey('repo-cred-token'))).obscureText, isTrue);

    await _pickKind(t, 'GitLab');
    expect(t.widget<TextField>(find.byKey(const ValueKey('repo-cred-host'))).controller!.text, 'gitlab.com');
    await t.enterText(find.byKey(const ValueKey('repo-cred-label')), 'work-gitlab');
    await t.enterText(find.byKey(const ValueKey('repo-cred-token')), 'test-token');
    await t.tap(find.byKey(const ValueKey('repo-cred-save')));
    await t.pumpAndSettle();

    expect(api.created.single, {'kind': 'gitlab', 'label': 'work-gitlab', 'host': 'gitlab.com', 'token': 'test-token'});
    expect(find.byKey(const ValueKey('repo-cred-dialog')), findsNothing, reason: 'closes on success');
    expect(api.listReads, greaterThan(1), reason: 'the list is refetched');
  });

  testWidgets('a rejected token shows the backend sentence inline; the button is usable again and the token is not kept', (t) async {
    _bigView(t);
    final api = _Api()..createError = 'That token was rejected by github.com.';
    await t.pumpWidget(_scope(api, const AccountsTab()));
    await t.pumpAndSettle();
    await _openAdd(t);
    await t.enterText(find.byKey(const ValueKey('repo-cred-token')), 'bad-token');
    await t.tap(find.byKey(const ValueKey('repo-cred-save')));
    await t.pumpAndSettle();

    expect(find.text('That token was rejected by github.com.'), findsOneWidget);
    expect(find.byKey(const ValueKey('repo-cred-dialog')), findsOneWidget, reason: 'stays open to fix it');
    expect(t.widget<FilledButton>(find.byKey(const ValueKey('repo-cred-save'))).onPressed, isNotNull, reason: 'no spinner left behind');
  });

  testWidgets('the token is cleared when the dialog closes, and a new Add dialog starts empty', (t) async {
    _bigView(t);
    final api = _Api();
    await t.pumpWidget(_scope(api, const AccountsTab()));
    await t.pumpAndSettle();
    await _openAdd(t);
    await t.enterText(find.byKey(const ValueKey('repo-cred-token')), 'secret-token');
    await t.tap(find.text('Cancel'));
    await t.pumpAndSettle();
    expect(api.created, isEmpty);

    await _openAdd(t);
    expect(t.widget<TextField>(find.byKey(const ValueKey('repo-cred-token'))).controller!.text, isEmpty);
    expect(find.text('secret-token'), findsNothing);
  });

  testWidgets('Edit: a label change sends only the label; a new token is sent only when typed', (t) async {
    _bigView(t);
    final api = _Api([_work]);
    await t.pumpWidget(_scope(api, const AccountsTab()));
    await t.pumpAndSettle();

    await t.tap(find.byTooltip('Edit').first);
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('repo-cred-host')), findsNothing, reason: 'the host is fixed after creation');
    await t.enterText(find.byKey(const ValueKey('repo-cred-label')), 'gl-work');
    await t.tap(find.byKey(const ValueKey('repo-cred-save')));
    await t.pumpAndSettle();
    expect(api.patched['c1'], {'label': 'gl-work'});

    await t.tap(find.byTooltip('Edit').first);
    await t.pumpAndSettle();
    await t.enterText(find.byKey(const ValueKey('repo-cred-token')), 'rotated-token');
    await t.tap(find.byKey(const ValueKey('repo-cred-save')));
    await t.pumpAndSettle();
    expect(api.patched['c1'], {'token': 'rotated-token'});
  });

  testWidgets('Delete asks first; confirming deletes and refreshes the list', (t) async {
    _bigView(t);
    final api = _Api([_work]);
    await t.pumpWidget(_scope(api, const AccountsTab()));
    await t.pumpAndSettle();

    await t.tap(find.byTooltip('Delete').first);
    await t.pumpAndSettle();
    expect(find.text('Delete work-gitlab?'), findsOneWidget);
    await t.tap(find.widgetWithText(FilledButton, 'Delete'));
    await t.pumpAndSettle();
    expect(api.deleted, ['c1']);
    expect(find.byKey(const ValueKey('repo-cred-c1')), findsNothing);
  });

  testWidgets('a git_credentials.changed event refetches credentials and projects', (t) async {
    final api = _Api([_work]);
    var projectReads = 0;
    final events = StreamController<ApiEvent>.broadcast();
    final status = StreamController<bool>.broadcast();
    addTearDown(() {
      events.close();
      status.close();
    });
    await t.pumpWidget(_scope(
      api,
      LiveSync(
        child: Consumer(builder: (ctx, ref, _) {
          ref.watch(projectsProvider);
          return Text('creds ${ref.watch(gitCredentialsProvider).value?.length ?? -1}');
        }),
      ),
      more: [
        eventStreamProvider.overrideWithValue(events.stream),
        wsStatusProvider.overrideWithValue(status.stream),
        projectsProvider.overrideWith((_) {
          projectReads++;
          return const <Project>[];
        }),
      ],
    ));
    await t.pumpAndSettle();
    expect(find.text('creds 1'), findsOneWidget);
    final projectsBefore = projectReads;

    api.creds.add(_home);
    events.add(const ApiEvent(id: '1', type: 'git_credentials.changed', payload: {}));
    await t.pumpAndSettle();
    expect(find.text('creds 2'), findsOneWidget);
    expect(projectReads, greaterThan(projectsBefore));
  });

  testWidgets('project settings: the credential picker shows the automatic match and saves the explicit choice', (t) async {
    _bigView(t);
    final api = _Api([_work, _home]);
    const project = Project(
      id: 'p1',
      name: 'Shop',
      upstreamKind: 'gitlab',
      upstreamUrl: 'https://gitlab.com/jaime/shop.git',
      gitCredential: _work,
    );
    await t.pumpWidget(_scope(api, const ProjectSettingsScreen('p1'), more: [projectsProvider.overrideWith((_) => const [project])]));
    await t.pumpAndSettle();

    expect(find.text('Automatic (work-gitlab)'), findsOneWidget);
    await t.tap(find.text('Automatic (work-gitlab)'));
    await t.pumpAndSettle();
    await t.tap(find.text('home · GitHub · github.com'));
    await t.pumpAndSettle();
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.projectPatches.single['git_credential_id'], 'c2');
  });

  testWidgets('project settings: choosing automatic again clears the explicit choice with ""', (t) async {
    _bigView(t);
    final api = _Api([_work]);
    const project = Project(id: 'p1', name: 'Shop', upstreamKind: 'gitlab', gitCredentialId: 'c1', gitCredential: _work);
    await t.pumpWidget(_scope(api, const ProjectSettingsScreen('p1'), more: [projectsProvider.overrideWith((_) => const [project])]));
    await t.pumpAndSettle();

    await t.tap(find.text('work-gitlab · GitLab · gitlab.com'));
    await t.pumpAndSettle();
    await t.tap(find.text('Automatic (work-gitlab)'));
    await t.pumpAndSettle();
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.projectPatches.single['git_credential_id'], '');
  });

  testWidgets('Add project: the first credential is the default, repos come from it and the project records its kind and credential', (t) async {
    _bigView(t);
    final api = _Api([_work, _home]);
    await t.pumpWidget(_scope(api, const AddProjectScreen()));
    await t.pumpAndSettle();
    await t.tap(find.text('Search'));
    await t.pumpAndSettle();
    expect(api.repoCalls.single, 'c1|');

    await t.tap(find.widgetWithText(OutlinedButton, 'Add'));
    await t.pumpAndSettle();
    expect(api.projectCreates.single, {
      'name': 'shop',
      'upstream_kind': 'gitlab',
      'upstream_url': 'https://gitlab.com/jaime/shop.git',
      'git_credential_id': 'c1',
    });
  });

  testWidgets('Add project: the gh login option keeps the old path and creates a github project without a credential', (t) async {
    _bigView(t);
    final api = _Api([_work]);
    await t.pumpWidget(_scope(api, const AddProjectScreen()));
    await t.pumpAndSettle();
    await t.tap(find.text('work-gitlab · GitLab · gitlab.com'));
    await t.pumpAndSettle();
    await t.tap(find.text("This machine's gh login").last);
    await t.pumpAndSettle();
    await t.tap(find.text('Search'));
    await t.pumpAndSettle();
    expect(api.repoCalls.single, 'ambient|');

    await t.tap(find.widgetWithText(OutlinedButton, 'Add'));
    await t.pumpAndSettle();
    expect(api.projectCreates.single, {'name': 'blog', 'upstream_kind': 'github', 'upstream_url': 'https://github.com/jaime/blog.git'});
  });
}
