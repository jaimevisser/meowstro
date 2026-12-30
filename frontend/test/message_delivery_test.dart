import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/delivery_logic.dart';
import 'package:meowstro/ui/center/chat/cat_bubble.dart';

void main() {
  const miso = CatRef(id: 'P', name: 'Miso', avatarSeed: 's', kind: 'purrvisor');
  Message msg(String delivery, {int created = 1000000, int delivered = 0}) => Message.fromJson({
        'id': 'M1', 'role': 'user', 'created_at': created, 'delivery': delivery, 'delivered_at': delivered,
        'from': {'id': 'P', 'name': 'Miso', 'avatar_seed': 's', 'kind': 'purrvisor'},
        'content': [{'type': 'text', 'text': 'Message from Miso: use on_demand'}],
      });

  test('the model reads delivery and delivered_at; older rows have none', () {
    final m = msg('mid_turn', delivered: 1002000);
    expect(m.delivery, 'mid_turn');
    expect(m.deliveredAt, 1002000);
    expect(Message.fromJson({'id': 'x', 'role': 'user'}).delivery, '');
  });

  test('delivery lines: queued, mid-turn, a late turn, dropped; untracked and prompt turns say nothing', () {
    expect(deliveryLabel(msg('queued'))!.pending, isTrue);
    expect(deliveryLabel(msg('queued'))!.text, contains('Queued'));
    expect(deliveryLabel(msg('mid_turn', delivered: 1002000))!.text, startsWith('Delivered mid-turn at '));
    expect(deliveryLabel(msg('mid_turn', delivered: 1002000))!.text, isNot(contains('after it was sent')));
    final late = deliveryLabel(msg('turn', delivered: 1000000 + 11 * 60000))!;
    expect(late.text, contains('when the turn ended'));
    expect(late.text, contains('11 min after it was sent'));
    expect(deliveryLabel(msg('turn', delivered: 1001000)), isNull);
    expect(deliveryLabel(msg('dropped'))!.problem, isTrue);
    expect(deliveryLabel(msg('')), isNull);
    expect(waitText(42000), '42 s');
    expect(waitText(125 * 60000), '2 h 5 min');
  });

  testWidgets('the cat bubble shows the delivery line only when there is one', (t) async {
    await t.pumpWidget(MaterialApp(home: Scaffold(body: CatBubble(miso, 'use on_demand', delivery: deliveryLabel(msg('queued'))))));
    expect(find.byKey(const ValueKey('cat-bubble-delivery')), findsOneWidget);
    expect(find.textContaining('Queued'), findsOneWidget);
    await t.pumpWidget(const MaterialApp(home: Scaffold(body: CatBubble(miso, 'use on_demand'))));
    expect(find.byKey(const ValueKey('cat-bubble-delivery')), findsNothing);
  });
}
