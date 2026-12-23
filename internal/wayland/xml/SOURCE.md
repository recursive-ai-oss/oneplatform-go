# Vendored protocol descriptions

Protocol XML read by `tools/wlgen`. Each file is unmodified and keeps the
permission notice in its own `<copyright>` block, which is its licence (MIT-style
for the Wayland and wayland-protocols files, a short permissive notice for
the wlr-protocols file).

| File | Origin | SHA-256 |
|---|---|---|
| wayland.xml | wayland 1.24.0, `/usr/share/wayland/wayland.xml` | 60abb5864546288a660f3d8af0c838fc87c85bb386582da23e52cb8476e9adbf |
| xdg-shell.xml | wayland-protocols 1.47, `stable/xdg-shell` | 5084e76386f6c3959bee957a784c57de204be0de3f57533ce07b4be0617b171a |
| viewporter.xml | wayland-protocols 1.47, `stable/viewporter` | dcb12279a03746301fe490aaed4b38a403485a925abfce2ccfceb644e104fe71 |
| linux-dmabuf-v1.xml | wayland-protocols 1.47, `stable/linux-dmabuf` (v4+ feedback) | ef39de11196083a41e865737f71e89a9ce3d61b94d2dbbed9b156cd89d6bb97f |
| tablet-v2.xml | wayland-protocols 1.47, `stable/tablet` (cursor-shape refers to its tool) | 3c2b4f39648bc1ce91b2b7767d79e674aaa4368001d16163cb1654ce02346423 |
| xdg-decoration-unstable-v1.xml | wayland-protocols 1.47, `unstable/xdg-decoration` | 73101094eedd2295ac48972a2562d6f99881fee68f3d4d403675837434ab7c70 |
| text-input-unstable-v3.xml | wayland-protocols 1.47, `unstable/text-input` | 2d08f2cddb463e169c23f1c34769de12ae255540e51ee8f515b54667d60b90ba |
| primary-selection-unstable-v1.xml | wayland-protocols 1.47, `unstable/primary-selection` | d568482ba84df6e531698b1f531810860995ca24d69495427fe43aee6017f52c |
| pointer-constraints-unstable-v1.xml | wayland-protocols 1.47, `unstable/pointer-constraints` | f980fac900ba1dcfbbe97f588fc17b893926bd2b57624563653a1bfe4d035948 |
| relative-pointer-unstable-v1.xml | wayland-protocols 1.47, `unstable/relative-pointer` | ab4930dd3084f732b6fdd12ee6dbd0a112a758ed8a57b170366391dbeb1a22ff |
| idle-inhibit-unstable-v1.xml | wayland-protocols 1.47, `unstable/idle-inhibit` | c2ac9f002c6669ca6c02eb9b587b8e9108e3ce6deab4a2de58b576f4f864ca38 |
| fractional-scale-v1.xml | wayland-protocols 1.47, `staging/fractional-scale` | 5941de5d28f427ecdadddc8623a6f6af0a30b0ab4726847236ba7a7652b81316 |
| cursor-shape-v1.xml | wayland-protocols 1.47, `staging/cursor-shape` | bb57d91e53a79dadab7c612dab87c233393cee73673feefa7442cfbfdd9aed2f |
| xdg-activation-v1.xml | wayland-protocols 1.47, `staging/xdg-activation` | d8418be2d5738d50aff788bef1c7574f33f26659aa045447ff2ef9b78c58fe01 |
| xdg-toplevel-icon-v1.xml | wayland-protocols 1.47, `staging/xdg-toplevel-icon` | 791dbfed89280c1b8031689955a03e9b2da55601be3c5854a6198e38cea4978f |
| xdg-foreign-unstable-v2.xml | wayland-protocols 1.47, `unstable/xdg-foreign` | 625d83fbb068f48e69e739eafde507f10cdfe7480146f3ac10af9a2ddf551c80 |
| xdg-foreign-unstable-v1.xml | wayland-protocols 1.47, `unstable/xdg-foreign` | bf5ea82077193a03b511e04f483a2a1bcf7f91e3e93bc550be4a69a74c0ad571 |
| pointer-gestures-unstable-v1.xml | wayland-protocols 1.47, `unstable/pointer-gestures` | 5cf5adedae4397b8aebf4d41c8c626112daf87aa689e86316b756e095ecda109 |
| appmenu.xml | written for this project: the org_kde_kwin_appmenu interfaces KWin offers for the global menu (our own text, this repository's licence) | 63b9166c475e66c659474a578b13e9678e17497ed5dfe8eabd7f7d45988a2524 |
| ext-data-control-v1.xml | wayland-protocols 1.47, `staging/ext-data-control` | 293deba5dfdb974fbcf8dcf891a30a51a36a8bba0047dc6bdf6a03194089b7fb |
| ext-idle-notify-v1.xml | wayland-protocols 1.47, `staging/ext-idle-notify` | e56a9c22684e6b46655f7221b798328e304c1efc8f63f01241a1cf8c070f4c30 |
| wlr-layer-shell-unstable-v1.xml | wlr-protocols, `unstable/wlr-layer-shell-unstable-v1.xml` (https://github.com/swaywm/wlr-protocols), the layer-shell protocol for keep-on-top and overlay windows | 996b8c66e1c2276c443336d4cb174634e8e5948823779042f244930525b79cc2 |

Recipe: copy the file, run `go generate ./internal/wayland`. Adding a protocol is
dropping its XML here and regenerating; the generator reports anything it
cannot express as an error naming the interface and message.
