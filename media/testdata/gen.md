The clips are generated with ffmpeg 8 from its own test sources:

- `*.mp4`: 128x96 at 10 pictures a second, five red then five blue, one second
  (`color` sources; H.264 and, for `deep.mp4`, 10-bit H.265). `rotated.mp4` is
  `colors.mp4` with a track header turned by 90 degrees, `full.mp4` full range.
- `film.mp4`: the tone of `tone.m4a` beside 64x48 H.264 pictures.
- `tone.*`: half a second of a 440 Hz sine at a quarter of full scale, two
  channels at 44100 frames a second (MP3, AAC LC in MPEG-4, FLAC; `tone.aac` is the AAC stream of
  `tone.m4a` in ADTS).
- `tone.opus` and `tone-opus.mp4`: half a second of the same tone, at an eighth
  of full scale times two, two channels of Opus at 48000 frames a second, in Ogg
  and in MPEG-4. `chained.opus` is `tone.opus` followed by a 0.2 s mono Ogg Opus
  stream with another serial number.
- `he.*` and `he2.*`: six seconds, 440 Hz on the left and 1000 Hz on the right
  at amplitude 16000 of 32768, 44100 frames a second, encoded by macOS 27
  `afconvert -d aach` (HE-AAC) and `-d aacp` (HE-AAC v2), as `-f m4af` and
  `-f adts`.
- `tone.ogg` (Vorbis), `tone.oga` (FLAC in Ogg), `vorbis.mka`, `opus.webm`,
  `flac.mka`, `aac.mkv`, `mp3.mka`: the same tone, or the `tone.*` file above
  copied into that container. `live.webm` is `tone.opus` written with `-live 1
  -output_ts_offset 100`; `bframes.mkv` is `tone.ogg` beside 64x48 H.264 with B
  pictures, with `-output_ts_offset 100`.
- `sweep.m4a` (AAC LC) and `sweep-opus.mp4` (Opus): half a second of a sine
  sweeping from 200 to 2000 Hz, so that a shift of any number of frames shows,
  at 44100 and 48000 frames a second. The first has its priming in an edit list.
