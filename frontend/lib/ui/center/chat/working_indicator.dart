import 'dart:async';
import 'dart:math';

import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/chat/cat_phrases.dart';

/// The index of the next phrase: random, but never the one shown before.
int nextCatPhraseIndex(int prev, int length, Random rng) {
  final i = rng.nextInt(length - 1);
  return i >= prev ? i + 1 : i;
}

/// A dim line under the transcript while the cat is working: a pulsing paw and a playful phrase.
/// The phrase changes every [interval] with a short fade. [random] and [interval] are for tests.
class WorkingIndicator extends StatefulWidget {
  final Random? random;
  final Duration interval;
  const WorkingIndicator({super.key, this.random, this.interval = const Duration(seconds: 6)});

  @override
  State<WorkingIndicator> createState() => _WorkingIndicatorState();
}

class _WorkingIndicatorState extends State<WorkingIndicator> with SingleTickerProviderStateMixin {
  late final Random _rng = widget.random ?? Random();
  late final AnimationController _pulse = AnimationController(vsync: this, duration: const Duration(milliseconds: 1200))..repeat(reverse: true);
  late int _index = _rng.nextInt(catPhrases.length);
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _timer = Timer.periodic(widget.interval, (_) => setState(() => _index = nextCatPhraseIndex(_index, catPhrases.length, _rng)));
  }

  @override
  void dispose() {
    _timer?.cancel();
    _pulse.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 4, 16, 6),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        FadeTransition(opacity: Tween(begin: .5, end: 1.0).animate(_pulse), child: const Icon(Icons.pets, size: 13, color: C.dim)),
        const SizedBox(width: 8),
        Flexible(
          child: AnimatedSwitcher(
            duration: const Duration(milliseconds: 300),
            child: Text(catPhrases[_index], key: ValueKey(_index), maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 12)),
          ),
        ),
      ]),
    );
  }
}
