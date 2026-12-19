import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// Brand mark for a git host kind ('github', 'gitlab'); other kinds ('none' = mesh only, unknown) get a neutral icon.
class GitKindIcon extends StatelessWidget {
  final String kind;
  final double size;
  const GitKindIcon(this.kind, {super.key, this.size = 16});
  @override
  Widget build(BuildContext context) {
    // Brand marks from Simple Icons (CC0).
    final (asset, color) = switch (kind) {
      'github' => ('assets/providers/github.svg', const Color(0xFFE6EDF3)),
      'gitlab' => ('assets/providers/gitlab.svg', const Color(0xFFFC6D26)),
      _ => (null, C.dim),
    };
    return asset == null
        ? Icon(Icons.hub_outlined, size: size, color: color)
        : SvgPicture.asset(asset, width: size, height: size, colorFilter: ColorFilter.mode(color, BlendMode.srcIn));
  }
}
