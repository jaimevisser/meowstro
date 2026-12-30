import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/knowledge_logic.dart';

/// What a cat message's delivery line says (docs/ui/storyboard.md "Cat messages"). [pending]: the cat has not seen
/// it yet; [problem]: it was never delivered.
class DeliveryLabel {
  final String text;
  final bool pending, problem;
  const DeliveryLabel(this.text, {this.pending = false, this.problem = false});
}

/// The delivery line under a message that waited for the cat, or null when delivery is not tracked (older messages).
/// A turn delivery right after sending says nothing: only a wait is worth a line.
DeliveryLabel? deliveryLabel(Message m) {
  final waited = m.deliveredAt > 0 && m.createdAt > 0 ? m.deliveredAt - m.createdAt : 0;
  final after = waited >= 5000 ? ', ${waitText(waited)} after it was sent' : '';
  switch (m.delivery) {
    case 'queued':
      return const DeliveryLabel('Queued: the cat sees it when its current turn ends', pending: true);
    case 'mid_turn':
      return DeliveryLabel('Delivered mid-turn at ${clockTime(m.deliveredAt)}$after');
    case 'turn':
      return waited >= 5000 ? DeliveryLabel('Delivered when the turn ended, at ${clockTime(m.deliveredAt)}$after') : null;
    case 'dropped':
      return const DeliveryLabel('Not delivered: the queue was cancelled or the node restarted', problem: true);
  }
  return null;
}

/// "12 s", "3 min", "2 h 5 min".
String waitText(int ms) {
  final s = ms ~/ 1000;
  if (s < 60) return '$s s';
  final m = s ~/ 60;
  if (m < 60) return '$m min';
  return m % 60 == 0 ? '${m ~/ 60} h' : '${m ~/ 60} h ${m % 60} min';
}
