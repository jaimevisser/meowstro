
import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// Small icon for a provider service (claude, copilot, …).
class ProviderIcon extends StatelessWidget {
  final String provider;
  final double size;
  const ProviderIcon(this.provider, {super.key, this.size = 14});
  @override
  Widget build(BuildContext context) {
    // Brand marks from Simple Icons (CC0), tinted for the dark UI.
    final (asset, color) = switch (provider) {
      'claude' => ('assets/providers/claude.svg', const Color(0xFFD97757)),
      'copilot' => ('assets/providers/copilot.svg', const Color(0xFFE6EDF3)),
      'agy' => ('assets/providers/agy.svg', const Color(0xFF4285F4)),
      'grok' => ('assets/providers/grok.svg', const Color(0xFFE6EDF3)),
      _ => (null, C.dim),
    };
    return Tooltip(
      message: provider,
      child: asset == null
          ? Icon(provider == 'fake' ? Icons.science_outlined : Icons.memory, size: size, color: color)
          : SvgPicture.asset(asset, width: size, height: size, colorFilter: ColorFilter.mode(color, BlendMode.srcIn)),
    );
  }
}
