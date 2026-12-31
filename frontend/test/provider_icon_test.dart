import 'package:material_ui/material_ui.dart';
import 'package:flutter_svg/flutter_svg.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/ui/common/widgets.dart';

void main() {
  testWidgets('agy shows its own tinted mark, not the fallback chip icon', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: Center(child: ProviderIcon('agy')))));
    await t.pump();
    final svg = t.widget<SvgPicture>(find.byType(SvgPicture));
    expect(svg.colorFilter, const ColorFilter.mode(Color(0xFF4285F4), BlendMode.srcIn));
    expect(find.byIcon(Icons.memory), findsNothing);
    expect(find.byTooltip('agy'), findsOneWidget);
  });

  testWidgets('grok shows its own tinted mark', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: Center(child: ProviderIcon('grok')))));
    await t.pump();
    final svg = t.widget<SvgPicture>(find.byType(SvgPicture));
    expect(svg.colorFilter, const ColorFilter.mode(Color(0xFFE6EDF3), BlendMode.srcIn));
    expect(find.byTooltip('grok'), findsOneWidget);
  });

  testWidgets('an unknown provider still shows the fallback chip icon', (t) async {
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: Center(child: ProviderIcon('mystery')))));
    expect(find.byIcon(Icons.memory), findsOneWidget);
    expect(find.byType(SvgPicture), findsNothing);
  });
}
