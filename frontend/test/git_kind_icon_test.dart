import 'package:material_ui/material_ui.dart';
import 'package:flutter_svg/flutter_svg.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/ui/common/git_kind_icon.dart';

void main() {
  testWidgets('github and gitlab show their brand mark', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: Row(children: [GitKindIcon('github'), GitKindIcon('gitlab')]))));
    await t.pump();
    expect(find.byType(SvgPicture), findsNWidgets(2));
    expect(find.byIcon(Icons.hub_outlined), findsNothing);
  });

  testWidgets('none and unknown kinds fall back to the neutral icon', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: Row(children: [GitKindIcon('none'), GitKindIcon('mystery')]))));
    expect(find.byIcon(Icons.hub_outlined), findsNWidgets(2));
    expect(find.byType(SvgPicture), findsNothing);
  });
}
