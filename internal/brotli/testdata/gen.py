#!/usr/bin/env python3
"""Writes the test vectors of the brotli package: <name>.raw and <name>.br.

The raw inputs are made here from a fixed seed (text drawn from a small word
list, byte noise with runs, and zeros); the compressed files come from the
reference compressor at several qualities and window sizes. Needs the
`brotli` package.  Usage: gen.py
"""
import os, random, brotli

here = os.path.dirname(os.path.abspath(__file__))

rnd = random.Random(7)
words = ('time year people way day man thing woman life child world school state family student group country problem hand part place case week '
         'company system program question work government number night point home water room mother area money story fact month lot right study book eye '
         'job word business issue side kind head house service friend father power hour game line end member law car city community name').split()
text = ' '.join(rnd.choice(words) for _ in range(6000)).encode()
noise = bytes(rnd.randrange(256) for _ in range(3000))
runs = b''.join(bytes([rnd.randrange(256)]) * rnd.randrange(1, 90) for _ in range(800))
mixed = (text[:5000] + noise + runs + text[:4000]) * 3
vectors = {
    'empty': b'',
    'one': b'x',
    'text': text,
    'noise': noise,
    'runs': runs,
    'mixed': mixed,
    'zeros': bytes(70000),
    'html': b'<!DOCTYPE html><html><head><title>Hello</title></head><body><p>The quick brown fox jumps over the lazy dog.</p></body></html>' * 5,
}
for name, raw in vectors.items():
    open(os.path.join(here, f'{name}.raw'), 'wb').write(raw)
    for q, lg in ((0, 16), (4, 18), (9, 22), (11, 24)):
        open(os.path.join(here, f'{name}.q{q}.br'), 'wb').write(brotli.compress(raw, quality=q, lgwin=lg))
