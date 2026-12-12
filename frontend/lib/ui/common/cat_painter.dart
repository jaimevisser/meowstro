import 'package:material_ui/material_ui.dart';

/// Port of the prototype's seeded cat generator (docs/ui/prototype/index.html).
/// Hash/rng are bit-exact (32-bit math done web-safely) so a seed gives the same cat everywhere.

int imul32(int a, int b) {
  a &= 0xFFFFFFFF;
  b &= 0xFFFFFFFF;
  final ah = a >> 16, al = a & 0xFFFF, bh = b >> 16, bl = b & 0xFFFF;
  // avoid shifts of large values (web ints are doubles)
  return (al * bl + (((ah * bl + al * bh) & 0xFFFF) * 65536)) & 0xFFFFFFFF;
}

int catHash(String s) {
  var h = 2166136261;
  for (final c in s.codeUnits) {
    h = (h ^ c) & 0xFFFFFFFF;
    h = imul32(h, 16777619);
  }
  return h & 0xFFFFFFFF;
}

/// mulberry32; returns a generator of doubles in [0,1).
double Function() catRng(int seed) {
  var a = seed & 0xFFFFFFFF;
  return () {
    a = (a + 0x6D2B79F5) & 0xFFFFFFFF;
    var t = imul32(a ^ (a >> 15), 1 | a);
    t = ((t + imul32(t ^ (t >> 7), 61 | t)) & 0xFFFFFFFF) ^ t;
    return (((t ^ (t >> 14)) & 0xFFFFFFFF)) / 4294967296.0;
  };
}

const catFur = ['#e8a35c', '#9aa0a8', '#2f2f35', '#f4ede2', '#c9794a', '#7a5b45', '#b9c3cf', '#d9b38c'];
const catEye = ['#7ed957', '#ffd23f', '#5ec8ff', '#ff9f43', '#c792ea'];
const catMark = ['none', 'patch', 'stripes', 'mask', 'bicolor', 'tuxedo', 'star'];

/// Purrvisors wear a bow tie like the logo's. Its colour comes from its own hash of the seed (not the fur/eye
/// generator), so adding it never changes how an existing cat looks.
const catBow = ['#E5484D', '#3E9BFF', '#9B6BFF', '#2FBF71', '#FFC53D', '#FF6FB5', '#14B8C6', '#F97316'];

String catBowFor(String seed) => catBow[(catRng(catHash('$seed:bowtie'))() * catBow.length).floor()];

class CatSpec {
  final String fur, alt, eye, mark;
  const CatSpec(this.fur, this.alt, this.eye, this.mark);
  bool get dark => fur == '#2f2f35';
  @override
  bool operator ==(Object other) => other is CatSpec && other.fur == fur && other.alt == alt && other.eye == eye && other.mark == mark;
  @override
  int get hashCode => Object.hash(fur, alt, eye, mark);
  @override
  String toString() => 'CatSpec($fur,$alt,$eye,$mark)';
}

CatSpec catSpecFor(String seed) {
  final r = catRng(catHash(seed));
  String pick(List<String> a) => a[(r() * a.length).floor()];
  final fur = pick(catFur);
  final alt = pick(catFur.where((c) => c != fur).toList());
  final eye = pick(catEye);
  final mark = pick(catMark);
  return CatSpec(fur, alt, eye, mark);
}

Color _c(String hex) => Color(0xFF000000 | int.parse(hex.substring(1), radix: 16));

class CatPainter extends CustomPainter {
  final String seed;
  final CatSpec spec;
  final bool bowtie;
  final String bowColor;
  CatPainter(this.seed, {this.bowtie = false, String? bowColor})
      : spec = catSpecFor(seed),
        bowColor = bowColor ?? catBowFor(seed);

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 100, size.height / 100);
    final fur = Paint()..color = _c(spec.fur);
    final alt = Paint()..color = _c(spec.alt);
    final earIn = Paint()..color = const Color(0xFFF2A0B0);
    Path poly(List<double> p) {
      final path = Path()..moveTo(p[0], p[1]);
      for (var i = 2; i < p.length; i += 2) {
        path.lineTo(p[i], p[i + 1]);
      }
      return path..close();
    }

    canvas.drawPath(poly([14, 46, 18, 8, 48, 26]), fur);
    canvas.drawPath(poly([86, 46, 82, 8, 52, 26]), fur);
    canvas.drawPath(poly([22, 36, 24, 18, 38, 27]), earIn);
    canvas.drawPath(poly([78, 36, 76, 18, 62, 27]), earIn);
    final face = Rect.fromCenter(center: const Offset(50, 56), width: 76, height: 68);
    canvas.drawOval(face, fur);

    canvas.save();
    canvas.clipPath(Path()..addOval(face));
    final stroke = Paint()
      ..color = _c(spec.alt)
      ..style = PaintingStyle.stroke
      ..strokeWidth = 3.5
      ..strokeCap = StrokeCap.round;
    switch (spec.mark) {
      case 'patch':
        canvas.drawOval(Rect.fromCenter(center: const Offset(38, 38), width: 22, height: 24), alt);
      case 'stripes':
        canvas.drawPath(Path()..moveTo(50, 20)..lineTo(50, 32)..moveTo(42, 21)..lineTo(44, 31)..moveTo(58, 21)..lineTo(56, 31), stroke);
      case 'mask':
        canvas.drawPath(Path()..moveTo(18, 42)..quadraticBezierTo(50, 28, 82, 42)..relativeLineTo(0, 8)..quadraticBezierTo(50, 40, 18, 50)..close(), alt);
      case 'bicolor':
        canvas.drawPath(Path()..moveTo(50, 16)..arcToPoint(const Offset(50, 76), radius: const Radius.elliptical(30, 28))..close(), alt);
      case 'tuxedo':
        canvas.drawPath(poly([50, 54, 34, 76, 66, 76]), Paint()..color = _c(spec.alt).withValues(alpha: .95));
      case 'star':
        canvas.drawPath(poly([50, 20, 53, 27, 60, 27, 54.5, 31.5, 56.5, 38.5, 50, 34, 43.5, 38.5, 45.5, 31.5, 40, 27, 47, 27]), alt);
    }
    canvas.restore();

    final eye = Paint()..color = _c(spec.eye);
    final pupil = Paint()..color = const Color(0xFF111111);
    for (final cx in [35.0, 65.0]) {
      canvas.drawOval(Rect.fromCenter(center: Offset(cx, 52), width: 14, height: 16), eye);
      canvas.drawOval(Rect.fromCenter(center: Offset(cx, 52), width: 5.2, height: 12), pupil);
    }
    canvas.drawPath(poly([45, 66, 55, 66, 50, 72]), earIn);
    final line = Paint()
      ..color = spec.dark ? const Color(0xFF999999) : const Color(0xFF333333)
      ..style = PaintingStyle.stroke
      ..strokeWidth = 2
      ..strokeCap = StrokeCap.round;
    canvas.drawPath(
        Path()
          ..moveTo(50, 72)
          ..quadraticBezierTo(45, 79, 39, 76)
          ..moveTo(50, 72)
          ..quadraticBezierTo(55, 79, 61, 76),
        line);
    final whisk = Paint()
      ..color = spec.dark ? const Color(0xFF999999) : const Color(0xFF555555)
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.5
      ..strokeCap = StrokeCap.round;
    canvas.drawPath(
        Path()
          ..moveTo(12, 62)..lineTo(28, 65)..moveTo(12, 72)..lineTo(28, 69)
          ..moveTo(88, 62)..lineTo(72, 65)..moveTo(88, 72)..lineTo(72, 69),
        whisk);
    if (bowtie) {
      final bow = _c(bowColor);
      final fill = Paint()..color = bow;
      final edge = Paint()
        ..color = bow
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.6
        ..strokeJoin = StrokeJoin.round;
      for (final p in [poly([50, 92, 36, 85, 36, 99]), poly([50, 92, 64, 85, 64, 99])]) {
        canvas.drawPath(p, fill);
        canvas.drawPath(p, edge);
      }
      canvas.drawRRect(RRect.fromRectAndRadius(const Rect.fromLTWH(46, 87, 8, 10), const Radius.circular(2.5)), Paint()..color = Color.lerp(bow, const Color(0xFF000000), .25)!);
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(CatPainter old) => old.seed != seed || old.bowtie != bowtie || old.bowColor != bowColor;
}

class CatAvatar extends StatelessWidget {
  final String seed;
  final double size;
  final bool bowtie; // purrvisors
  final String? bowColor; // default: derived from the seed
  const CatAvatar(this.seed, {super.key, this.size = 30, this.bowtie = false, this.bowColor});
  @override
  Widget build(BuildContext context) => RepaintBoundary(child: CustomPaint(size: Size(size, size), painter: CatPainter(seed, bowtie: bowtie, bowColor: bowColor)));
}
