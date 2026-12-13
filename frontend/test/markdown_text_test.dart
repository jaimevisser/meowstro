import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/ui/common/markdown_text.dart';

Future<void> _pump(WidgetTester t, String md) => t.pumpWidget(MaterialApp(home: Scaffold(body: SingleChildScrollView(child: MarkdownText(md)))));

void main() {
  testWidgets('renders markdown instead of raw syntax', (t) async {
    await _pump(t, '# Title\n\nSome **bold** and `code`.\n\n- one\n- two\n\n```go\nfmt.Println("hi")\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n');
    bool has(String x) => find.textContaining(x, findRichText: true).evaluate().isNotEmpty;
    expect(has('Title'), isTrue);
    expect(has('# Title'), isFalse);
    expect(has('bold'), isTrue);
    expect(has('**bold**'), isFalse);
    expect(has('fmt.Println("hi")'), isTrue);
    expect(has('```'), isFalse);
    expect(has('one'), isTrue);
    expect(has('- one'), isFalse);
    expect(find.byIcon(Icons.copy), findsOneWidget);
  });

  testWidgets('partial markdown while streaming does not throw', (t) async {
    for (final md in ['', '**bol', '```go\nfunc main() {', '| a | b |\n|---', '[link](http', '- ', '> ', '![img](', '1. one\n2.']) {
      await _pump(t, md);
      expect(t.takeException(), isNull, reason: md);
    }
  });

  test('only web and mail links are opened', () async {
    await openMarkdownLink('file:///etc/passwd');
    await openMarkdownLink('javascript:alert(1)');
    await openMarkdownLink(null);
  });
}
