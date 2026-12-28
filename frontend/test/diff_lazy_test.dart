import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/right/changes_list.dart';
import 'package:meowstro/ui/right/diff_pane.dart';

Future<void> _pump(WidgetTester t, Widget w) async {
  t.view.physicalSize = const Size(900, 700);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(MaterialApp(home: Scaffold(body: w)));
  await t.pump();
}

String _bigDiff(int lines) {
  final b = StringBuffer('diff --git a/big.go b/big.go\n@@ -1,1 +1,$lines @@\n');
  for (var i = 0; i < lines; i++) {
    b.write('+line $i of a very large generated file\n');
  }
  return b.toString();
}

void main() {
  test('DiffResult reads the truncation fields and tolerates an older backend', () {
    final newer = DiffResult.fromJson({'unified': 'x', 'truncated': true, 'total_bytes': 3000000});
    expect(newer.truncated, isTrue);
    expect(newer.totalBytes, 3000000);
    final older = DiffResult.fromJson({'unified': 'x'});
    expect(older.unified, 'x');
    expect(older.truncated, isFalse);
    expect(older.totalBytes, isNull);
  });

  testWidgets('a 100k-line diff builds only the visible rows', (t) async {
    final diff = _bigDiff(100000);
    expect(diff.split('\n').length, greaterThan(100000));
    await _pump(t, UnifiedDiffView(diff));
    // the lazy list builds about one screen of rows, never 100k of them
    expect(find.byType(Text).evaluate().length, lessThan(200));
    expect(find.textContaining('line 0 of'), findsOneWidget);
    expect(find.textContaining('line 99999 of'), findsNothing);
  });

  testWidgets('truncated diff shows the banner with the size', (t) async {
    await _pump(t, UnifiedDiffView(_bigDiff(10), truncated: true, totalBytes: 1258291));
    expect(find.byKey(const ValueKey('diff-truncated')), findsOneWidget);
    expect(find.text('Diff truncated (1.2 MB total); view a single file'), findsOneWidget);
  });

  testWidgets('truncated without a size still shows the banner', (t) async {
    await _pump(t, UnifiedDiffView(_bigDiff(10), truncated: true));
    expect(find.text('Diff truncated; view a single file'), findsOneWidget);
  });

  testWidgets('a complete diff has no banner', (t) async {
    await _pump(t, UnifiedDiffView(_bigDiff(10)));
    expect(find.byKey(const ValueKey('diff-truncated')), findsNothing);
  });

  testWidgets('a 7000-file change list is lazy and keeps its rows reachable', (t) async {
    final files = [for (var i = 0; i < 7000; i++) FileChange('pkg/f$i.go', 'M', 1, 0)];
    await _pump(
      t,
      ChangesList(
        changes: ChangeSet(files: files),
        selectedPath: '',
        selectedLayer: 'all',
        onPick: (p, l) {},
      ),
    );
    expect(find.text('All files (7000)'), findsOneWidget);
    expect(find.byType(InkWell).evaluate().length, lessThan(100));
    expect(find.byKey(const ValueKey('file-all-pkg/f6999.go')), findsNothing);
    expect(find.byKey(const ValueKey('file-all-pkg/f0.go')), findsOneWidget);
  });
}
