import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/cat_filter.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:shared_preferences/shared_preferences.dart';

Future<void> _settle() =>
    Future<void>.delayed(const Duration(milliseconds: 20));

ProviderContainer _container() {
  final c = ProviderContainer();
  addTearDown(c.dispose);
  return c;
}

final _pv1 = Agent(
  id: 'pv1',
  name: 'Whiskers',
  kind: 'purrvisor',
  projectId: 'p1',
  projectIds: const ['p1'],
);
final _pv2 = Agent(
  id: 'pv2',
  name: 'Pickles',
  kind: 'purrvisor',
  projectId: 'p2',
  projectIds: const ['p2'],
);
// kittens: k1 and k2 under Whiskers (k2 is a sibling of k1), k3 spawned by k1, k4 under Pickles
final _k1 = Agent(id: 'k1', name: 'Biscuit', projectId: 'p1', parentId: 'pv1');
final _k2 = Agent(id: 'k2', name: 'Mochi', projectId: 'p1', parentId: 'pv1');
final _k3 = Agent(id: 'k3', name: 'Tofu', projectId: 'p1', parentId: 'k1');
final _k4 = Agent(id: 'k4', name: 'Nori', projectId: 'p2', parentId: 'pv2');
final _loner = Agent(id: 'k5', name: 'Solo', projectId: 'p1');
// a kitten shared by two projects
final _shared = Agent(
  id: 'k6',
  name: 'Shared',
  projectId: 'p1',
  projectIds: const ['p1', 'p2'],
);
final _all = [_pv1, _pv2, _k1, _k2, _k3, _k4, _loner, _shared];
final _projects = [
  Project(id: 'p1', name: 'meow'),
  Project(id: 'p2', name: 'site'),
];

Set<String>? _ids(AppView v, String id, {List<Agent>? agents}) => catFilterFor(
  view: v,
  selectedId: id,
  agents: agents ?? _all,
  projects: _projects,
)?.ids;

void main() {
  group('settings are remembered like the other UI prefs', () {
    test(
      'both switches are off by default, and nothing is collapsed',
      () async {
        SharedPreferences.setMockInitialValues({});
        final c = _container();
        expect(c.read(hideCatMessagesProvider), isFalse);
        expect(c.read(filterCatsProvider), isFalse);
        expect(c.read(collapsedSectionsProvider), isEmpty);
        await _settle();
        expect(c.read(hideCatMessagesProvider), isFalse);
        expect(c.read(filterCatsProvider), isFalse);
        expect(c.read(collapsedSectionsProvider), isEmpty);
      },
    );

    test('a switch is saved and read back by a new app start', () async {
      SharedPreferences.setMockInitialValues({});
      final c = _container();
      await c.read(hideCatMessagesProvider.notifier).set(true);
      await c.read(filterCatsProvider.notifier).set(true);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(hideCatMessagesKey), isTrue);
      expect(prefs.getBool(filterCatsKey), isTrue);

      final restarted = _container();
      expect(
        restarted.read(hideCatMessagesProvider),
        isFalse,
      ); // the stored value arrives after the first read
      expect(restarted.read(filterCatsProvider), isFalse);
      await _settle();
      expect(restarted.read(hideCatMessagesProvider), isTrue);
      expect(restarted.read(filterCatsProvider), isTrue);
    });

    test('a change made before the stored value arrives is kept', () async {
      SharedPreferences.setMockInitialValues({hideCatMessagesKey: true});
      final c = _container();
      await c.read(hideCatMessagesProvider.notifier).set(false);
      await _settle();
      expect(c.read(hideCatMessagesProvider), isFalse);
    });

    test('collapsed sections are saved and read back', () async {
      SharedPreferences.setMockInitialValues({});
      final c = _container();
      c.read(collapsedSectionsProvider.notifier).toggle(sectionKittens);
      c.read(collapsedSectionsProvider.notifier).toggle(sectionProjects);
      expect(c.read(collapsedSectionsProvider), {
        sectionKittens,
        sectionProjects,
      });
      c
          .read(collapsedSectionsProvider.notifier)
          .toggle(sectionProjects); // expands again
      await _settle();
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getStringList(collapsedSectionsKey), [sectionKittens]);

      final restarted = _container();
      restarted.read(collapsedSectionsProvider);
      await _settle();
      expect(restarted.read(collapsedSectionsProvider), {sectionKittens});
    });
  });

  group('hiddenInChat', () {
    const me = 'k1';
    const fromPurr = CatRef(id: 'pv1', name: 'Whiskers', kind: 'purrvisor');
    const fromPeer = CatRef(id: 'k9', name: 'Tofu');
    const fromSelf = CatRef(id: 'k1', name: 'Biscuit');

    Message msg({CatRef? from, String role = 'assistant'}) =>
        Message(id: 'm', role: role, from: from);

    test('the switch off hides nothing', () {
      expect(
        hiddenInChat(msg(from: fromPeer), me, hideCatMessages: false),
        isFalse,
      );
    });

    test('a message from another cat is hidden', () {
      expect(
        hiddenInChat(msg(from: fromPeer), me, hideCatMessages: true),
        isTrue,
      );
      expect(
        hiddenInChat(msg(from: fromPurr), me, hideCatMessages: true),
        isTrue,
      );
    });

    test('the user and the cat\'s own messages stay', () {
      expect(
        hiddenInChat(msg(role: 'user'), me, hideCatMessages: true),
        isFalse,
      );
      expect(hiddenInChat(msg(), me, hideCatMessages: true), isFalse);
      expect(
        hiddenInChat(msg(from: fromSelf), me, hideCatMessages: true),
        isFalse,
      );
    });
  });

  group('catFilterFor', () {
    test('no cat or project selected: no filter, every cat listed', () {
      expect(
        catFilterFor(
          view: AppView.empty,
          selectedId: '',
          agents: _all,
          projects: _projects,
        ),
        isNull,
      );
      expect(_ids(AppView.hairballs, ''), isNull);
      expect(_ids(AppView.settings, 'pv1'), isNull);
      expect(_ids(AppView.spawn, 'p1'), isNull);
      expect(applyCatFilter(_all, null), _all);
    });

    test('a project keeps the cats whose projects include it (project_ids, or project_id when that is empty)', () {
      expect(_ids(AppView.project, 'p1'), {
        'pv1',
        'k1',
        'k2',
        'k3',
        'k5',
        'k6',
      });
      expect(_ids(AppView.projectGit, 'p2'), {'pv2', 'k4', 'k6'});
      expect(_ids(AppView.projectSettings, 'p2'), {'pv2', 'k4', 'k6'});
      expect(_ids(AppView.projectFiles, 'p1'), {
        'pv1',
        'k1',
        'k2',
        'k3',
        'k5',
        'k6',
      });
    });

    test('an unknown project narrows nothing', () {
      expect(_ids(AppView.project, 'gone'), isNull);
    });

    test(
      'a Purrvisor keeps itself and every kitten below it, however deep',
      () {
        expect(_ids(AppView.agent, 'pv1'), {'pv1', 'k1', 'k2', 'k3'});
        expect(_ids(AppView.agent, 'pv2'), {'pv2', 'k4'});
      },
    );

    test('a kitten keeps its parent, its siblings and itself', () {
      expect(_ids(AppView.agent, 'k1'), {'k1', 'pv1', 'k2'});
      expect(_ids(AppView.agent, 'k2'), {'k2', 'pv1', 'k1'});
    });

    test('a kitten spawned by a kitten keeps that kitten as its parent', () {
      expect(_ids(AppView.agent, 'k3'), {'k3', 'k1'});
    });

    test('a kitten without a parent lists only itself', () {
      expect(_ids(AppView.agent, 'k5'), {'k5'});
    });

    test('an unknown cat narrows nothing', () {
      expect(_ids(AppView.agent, 'gone'), isNull);
    });

    test('a parent cycle does not loop forever', () {
      final cyc = [
        Agent(id: 'pv1', name: 'Whiskers', kind: 'purrvisor', parentId: 'k1'),
        Agent(id: 'k1', name: 'Biscuit', parentId: 'pv1'),
      ];
      expect(_ids(AppView.agent, 'pv1', agents: cyc), {'pv1', 'k1'});
    });

    test('applyCatFilter keeps the listed cats in their order', () {
      final f = catFilterFor(
        view: AppView.agent,
        selectedId: 'pv1',
        agents: _all,
        projects: _projects,
      );
      expect(applyCatFilter(_all, f).map((a) => a.id), [
        'pv1',
        'k1',
        'k2',
        'k3',
      ]);
    });

    test('the label says what the filter is', () {
      expect(
        catFilterFor(
          view: AppView.project,
          selectedId: 'p1',
          agents: _all,
          projects: _projects,
        )!.label,
        'Only cats in project meow',
      );
      expect(
        catFilterFor(
          view: AppView.agent,
          selectedId: 'pv1',
          agents: _all,
          projects: _projects,
        )!.label,
        'Only the kittens of Whiskers',
      );
      expect(
        catFilterFor(
          view: AppView.agent,
          selectedId: 'k1',
          agents: _all,
          projects: _projects,
        )!.label,
        'Only Biscuit, Whiskers and siblings',
      );
    });

    test('a Purrvisor narrows only the Kittens list; a project and a kitten narrow both', () {
      CatFilter f(AppView v, String id) => catFilterFor(view: v, selectedId: id, agents: _all, projects: _projects)!;
      final pv = f(AppView.agent, 'pv1');
      expect((pv.purrvisors, pv.kittens), (false, true));
      final kitten = f(AppView.agent, 'k1');
      expect((kitten.purrvisors, kitten.kittens), (true, true));
      final project = f(AppView.project, 'p1');
      expect((project.purrvisors, project.kittens), (true, true));
    });
  });
}
