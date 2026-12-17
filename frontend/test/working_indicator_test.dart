import 'dart:math';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/ui/center/chat/cat_phrases.dart';
import 'package:meowstro/ui/center/chat/working_indicator.dart';

String _shown(WidgetTester t) => t.widgetList<Text>(find.descendant(of: find.byType(AnimatedSwitcher), matching: find.byType(Text))).last.data!;

void main() {
  test('the phrase list has at least 50 distinct, non-empty phrases that end in an ellipsis', () {
    expect(catPhrases.length, greaterThanOrEqualTo(50));
    expect(catPhrases.toSet().length, catPhrases.length);
    for (final p in catPhrases) {
      expect(p.trim(), isNotEmpty);
      expect(p.endsWith('…'), isTrue, reason: p);
    }
  });

  test('the next phrase is never the one before it', () {
    final rng = Random(3);
    var prev = 0;
    for (var i = 0; i < 500; i++) {
      final next = nextCatPhraseIndex(prev, catPhrases.length, rng);
      expect(next, isNot(prev));
      expect(next, inInclusiveRange(0, catPhrases.length - 1));
      prev = next;
    }
  });

  testWidgets('shows a phrase from the list and rotates it after the interval, never repeating the last', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: WorkingIndicator(interval: Duration(seconds: 6)))));
    await t.pump();
    var last = _shown(t);
    expect(catPhrases, contains(last));

    await t.pump(const Duration(seconds: 5));
    expect(_shown(t), last, reason: 'no change before the interval');

    // the fade may still be running at each read; the newest phrase is the last Text in the switcher
    await t.pump(const Duration(milliseconds: 1500));
    for (var i = 0; i < 20; i++) {
      final now = _shown(t);
      expect(catPhrases, contains(now));
      expect(now, isNot(last), reason: 'rotation repeated the previous phrase');
      last = now;
      await t.pump(const Duration(seconds: 6));
    }
  });

  testWidgets('the first phrase is picked from the injected Random', (t) async {
    Future<String> firstPhrase(int seed) async {
      await t.pumpWidget(MaterialApp(home: Scaffold(body: WorkingIndicator(random: Random(seed)))));
      await t.pump();
      final shown = _shown(t);
      await t.pumpWidget(const SizedBox());
      return shown;
    }

    expect(await firstPhrase(42), await firstPhrase(42));
  });
}
