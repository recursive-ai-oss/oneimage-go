// Floor timings for the rows that have no pure-Go competitor: the published
// C# package does the same task on the same machine, through its public API.
// Usage: dotnet run -c Release -- <input dir> <degree> [row ...]
// Rows: webp-lossy-400x300, webp-lossy-2000x1500, icc-cmyk, metafile, layers10,
// pdf-vector, pdf-text, pdf-image (page 1 at 150 dpi from bytes to pixels).
using System.Diagnostics;
using OneImage;
using OneImage.Layers;
using OneImage.Metafile;
using OneImage.Pdf;

static class Floors
{
    static double Time(Action act, int minRuns = 10, double minSeconds = 2.0)
    {
        act(); act(); // warm-up: tiered JIT settles
        var times = new List<double>();
        var total = Stopwatch.StartNew();
        while (times.Count < minRuns || total.Elapsed.TotalSeconds < minSeconds)
        {
            var sw = Stopwatch.StartNew();
            act();
            times.Add(sw.Elapsed.TotalMilliseconds);
            if (times.Count >= 200) break;
        }
        times.Sort();
        return times[times.Count / 2]; // median
    }

    static void Main(string[] args)
    {
        string dir = args[0];
        int degree = int.Parse(args[1]);
        var rows = new HashSet<string>(args.Skip(2));
        ImageEngine.DefaultCallDegree = degree;
        ImageEngine.MaxDegree = Math.Max(degree, ImageEngine.MaxDegree);
        Console.WriteLine($"# degree {degree}, {Environment.ProcessorCount} logical cores, {System.Runtime.InteropServices.RuntimeInformation.FrameworkDescription}");
        bool want(string r) => rows.Count == 0 || rows.Contains(r);

        foreach (var (name, file) in new[] { ("webp-lossy-400x300", "photo400.png"), ("webp-lossy-2000x1500", "photo2000.png") })
        {
            if (!want(name)) continue;
            Image img = Image.Load(Path.Combine(dir, file));
            Rgba32[] px = img.ToArray<Rgba32>();
            Image src = Image.FromPixels<Rgba32>(px, img.Width, img.Height);
            var opts = new SaveOptions { MaxDegree = degree, EncoderOptions = new WebPEncoderOptions { Quality = 75 } };
            var ms = new MemoryStream();
            double t = Time(() => { ms.SetLength(0); src.Save(ms, WebPFormat.Instance, opts); });
            Console.WriteLine($"{name}\t{t:F2} ms\t{ms.Length} bytes");
        }

        if (want("icc-cmyk"))
        {
            const int w = 2048, h = 2048;
            var px = new Cmyk32[w * h];
            var raw = new byte[w * h * 4];
            for (int i = 0; i < raw.Length; i++) raw[i] = (byte)(i * 7 + (i >> 9));
            for (int i = 0; i < px.Length; i++) px[i] = new Cmyk32(raw[4 * i], raw[4 * i + 1], raw[4 * i + 2], raw[4 * i + 3]);
            Image src = Image.FromPixels<Cmyk32>(px, w, h);
            Image conv = src.ConvertColor(ColorProfile.Srgb);
            var dst = new Rgba32[w * h];
            double t = Time(() => conv.CopyPixelsTo(dst, new ImageRect(0, 0, w, h)));
            Console.WriteLine($"icc-cmyk\t{t:F2} ms\t{dst[12345]}");
        }

        if (want("metafile"))
        {
            byte[] emf = File.ReadAllBytes(Path.Combine(dir, "drawing.emf"));
            var config = new ImageConfiguration().Add(MetafileFormat.Instance).Add(PngFormat.Instance);
            var dst = new Rgba32[1000 * 750];
            double t = Time(() =>
            {
                Image im = Image.Load(emf, new LoadOptions { Configuration = config });
                im.Resize(width: 1000, height: 750, fit: Fit.Stretch).CopyPixelsTo(dst, new ImageRect(0, 0, 1000, 750));
            });
            int drawn = 0;
            foreach (var p in dst) if (p.A != 0) drawn++;
            Console.WriteLine($"metafile\t{t:F2} ms\tdrawn {drawn}");
        }

        foreach (var page in new[] { "vector", "text", "image" })
        {
            if (!want("pdf-" + page)) continue;
            byte[] pdf = File.ReadAllBytes(Path.Combine(dir, page + ".pdf"));
            var config = new ImageConfiguration().Add(new PdfFormat(new PdfRenderOptions { Dpi = 150 }));
            var dst = new Rgba32[1275 * 1650];
            double t = Time(() =>
            {
                Image im = Image.Load(pdf, new LoadOptions { Configuration = config });
                im.Frames[0].ToImage().CopyPixelsTo(dst, new ImageRect(0, 0, 1275, 1650));
            });
            int ink = 0;
            foreach (var p in dst) if (p.R != 255 || p.G != 255 || p.B != 255) ink++;
            Console.WriteLine($"pdf-{page}\t{t:F2} ms\tink {ink}");
        }

        if (want("layers10"))
        {
            using var doc = new Document(6000, 4000, new DocumentOptions());
            PixelLayer top = null!;
            // Opaque noise layers (a different colour in every pixel) at 50%, so no
            // tile is uniform and every tile is blended for real.
            for (int i = 0; i < 10; i++)
            {
                var noise = new Rgba32[6000 * 4000];
                uint x = (uint)(2463534242 + i * 7919);
                for (int j = 0; j < noise.Length; j++)
                {
                    x ^= x << 13; x ^= x >> 17; x ^= x << 5;
                    noise[j] = new Rgba32((byte)x, (byte)(x >> 8), (byte)(x >> 16), 255);
                }
                var layer = doc.Add(doc.CreatePixelLayer("l", Image.FromPixels<Rgba32>(noise, 6000, 4000), x: 0, y: 0));
                layer.Opacity = 0.5f;
                top = layer;
            }
            var dst = new Rgba32[6000 * 4000];
            bool flip = false;
            double t = Time(() =>
            {
                // An edit makes the document's own tile cache stale, so every tile is blended again.
                top.Opacity = (flip = !flip) ? 0.5f : 0.5001f;
                doc.Render().CopyPixelsTo(dst, new ImageRect(0, 0, 6000, 4000));
            }, 5, 2.0);
            Console.WriteLine($"layers10\t{t:F2} ms\t{dst[1000]}");
        }
    }
}
