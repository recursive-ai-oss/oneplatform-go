# Where the message layouts come from

The protocol has no published specification. These are frames seen on the
socket between stock clients and a private PipeWire 1.0.5 server (protocol
version 35), recorded by a proxy between the two. `recorded.txt` holds those
that carry no names of a user or a machine, without their 20-byte descriptors.
No source of any server or client library was read.

A descriptor is five big-endian 32-bit numbers: length, channel (all ones for
control), offset high, offset low, flags. A control message is tagged values:
command, tag, then the body below. `L` is a 32-bit number.

| command | name here | client | shown by |
|---|---|---|---|
| 8 | authenticate | L version, x cookie of 256 bytes | first message of every client; reply: L version |
| 9 | set client name | property list | second message of every client |
| 3 | create playback | as `playbackBody` | `paplay`; `recorded.txt` "create" and "created" (L channel, L stream index, L bytes wanted, then values not used) |
| 12 | drain | L channel | `paplay`; "drain", answered by an empty reply |
| 4 | delete playback | L channel | `paplay`; "delete" |
| 61 | request (server) | L channel, L bytes | "request" |
| 86 | started (server, not used) | L channel | "started" |
| 41 | cork | L channel, boolean (true stops) | libpulse `pa_stream_cork`; "cork" |
| 42 | flush | L channel | `pa_stream_flush`; "flush" |
| 14 | latency | L channel, T the client's time | libpulse timing updates; "latency", answered by "timing": U device latency, U source latency, boolean playing, T client's time, T server's time, r write index, r read index (bytes), R underrun for, R playing for |
| 37 | set stream volume | L stream index, v per-channel volumes | `pa_context_set_sink_input_volume`; "volume" |
| 69 | set stream mute | L stream index, boolean | `pa_context_set_sink_input_mute`; "mute" |
| 63 | underflow (server) | L channel, r read index | "underflow" |
| 2 | reply | | every exchange; 0, error, carries an L error number |

Channel maps (the `m` value of a stream) were recorded from libpulse streams
made with `pa_channel_map_init_extend` for 1 to 8 channels: the bytes are the
values of `pa_channel_position_t`. That ordering is libpulse's, not the one used
here, so the numbers of the positions that did not occur in a recording (rear
centre, side left, side right) are those `pa_channel_map_parse` returns for
their names.

The server sent nothing to a client whose stream was killed with `pactl
kill-sink-input`, so no message for that is handled.

A sink's volume numbers are the cube root of the factor on the samples (public
reference of `pa_sw_volume_from_linear`); factors of 0.5 and 0.1 set through this client
gave 0.5 and 0.1 of the level at the sink's monitor.
