"""Star Citizen Search offline enhancement factory (v0.2 Module 2).

This package runs only at build time / in CI. The player-facing Go binary never
imports Python or any model runtime. Every heavy dependency (pypinyin, numpy,
onnxruntime) has a deterministic stdlib fallback so the factory can run and be
tested in a bare environment.
"""

__version__ = "0.2.0"
