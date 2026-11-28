#!/usr/bin/env python3
"""
Synthesizes an 86-second (44 bars @ 124 BPM) upbeat nu-disco / modern SaaS promo soundtrack
with frame-accurate tactile SFX synced to the 3D laptop opening, 7 story acts, and laptop outro.
Output: 48 kHz, 16-bit stereo WAV.
"""
import math
import os
import numpy as np
from scipy.signal import butter, sosfilt
from scipy.io import wavfile

SR = 48000
BPM = 124.0
BEAT = 60.0 / BPM            # 0.4838709677s
BAR = BEAT * 4.0             # 1.9354838710s
TOTAL_BARS = 44              # 85.161s
DURATION = 86.0
N = int(round(DURATION * SR))

rng = np.random.default_rng(20261128)

def midi_to_hz(m):
    return 440.0 * (2.0 ** ((m - 69.0) / 12.0))

def lp(sig, cutoff, order=3):
    sos = butter(order, min(cutoff, SR * 0.45) / (SR * 0.5), btype='low', output='sos')
    return sosfilt(sos, sig)

def hp(sig, cutoff, order=2):
    sos = butter(order, max(cutoff, 20.0) / (SR * 0.5), btype='high', output='sos')
    return sosfilt(sos, sig)

def bp(sig, lo, hi, order=2):
    sos = butter(order, [max(lo, 20.0) / (SR * 0.5), min(hi, SR * 0.45) / (SR * 0.5)], btype='band', output='sos')
    return sosfilt(sos, sig)

def mix_mono(buf, t0, sig, gain=1.0, pan=0.0):
    i0 = int(round(t0 * SR))
    if i0 >= N or i0 + len(sig) <= 0:
        return
    s0 = max(0, -i0)
    d0 = max(0, i0)
    ln = min(len(sig) - s0, N - d0)
    if ln <= 0:
        return
    p = (pan + 1.0) * 0.5
    gl = math.cos(p * math.pi * 0.5) * gain
    gr = math.sin(p * math.pi * 0.5) * gain
    chunk = sig[s0:s0 + ln]
    buf[d0:d0 + ln, 0] += chunk * gl
    buf[d0:d0 + ln, 1] += chunk * gr

# ---------- Drums ----------
def synth_kick(dur=0.22, punch=1.0):
    n = int(dur * SR)
    t = np.arange(n) / SR
    freq = 47.0 + 115.0 * np.exp(-t / 0.026)
    phase = 2.0 * np.pi * np.cumsum(freq) / SR
    body = np.sin(phase) * np.exp(-t / 0.085)
    click = bp(rng.standard_normal(n), 1800, 5500) * np.exp(-t / 0.005) * 0.28 * punch
    return np.tanh((body + click) * 1.45)

def synth_clap(dur=0.19):
    n = int(dur * SR)
    t = np.arange(n) / SR
    noise = rng.standard_normal(n)
    env = np.zeros(n)
    for d in (0.0, 0.010, 0.021):
        tt = np.maximum(0.0, t - d)
        mask = t >= d
        env[mask] += np.exp(-tt[mask] / 0.011) * 0.6
    tail = np.exp(-np.maximum(0.0, t - 0.022) / 0.055) * (t >= 0.022) * 0.75
    clap = bp(noise * (env + tail), 950, 4200, order=2)
    snap = np.sin(2 * np.pi * 195 * t) * np.exp(-t / 0.028) * 0.25
    return clap * 0.85 + snap

def synth_hat(open_hat=False):
    dur = 0.22 if open_hat else 0.048
    n = int(dur * SR)
    t = np.arange(n) / SR
    noise = rng.standard_normal(n)
    metal = np.sin(2 * np.pi * 7820 * t) + np.sin(2 * np.pi * 10430 * t)
    sig = hp(noise + 0.12 * metal, 7200, order=3)
    decay = 0.075 if open_hat else 0.016
    return sig * np.exp(-t / decay)

def synth_shaker():
    n = int(0.045 * SR)
    t = np.arange(n) / SR
    env = np.sin(np.pi * np.clip(t / 0.045, 0, 1)) ** 1.5
    return bp(rng.standard_normal(n), 4500, 11000) * env

# ---------- Melodic Instruments ----------
def synth_bass_note(midi, dur):
    n = int(dur * SR)
    t = np.arange(n) / SR
    f = midi_to_hz(midi)
    saw = 2.0 * ((t * f) % 1.0) - 1.0
    sub = np.sin(2 * np.pi * f * t)
    raw = 0.60 * saw + 0.55 * sub
    bright = lp(raw, 1300) * np.exp(-t / 0.085) * 0.55
    warm = lp(raw, 360) * 0.85
    sig = bright + warm
    atk = np.minimum(1.0, t / 0.005)
    rel = np.minimum(1.0, (dur - t) / 0.025)
    return np.tanh(sig * atk * rel * 1.15)

def synth_rhodes_note(midi, dur):
    n = int(dur * SR)
    t = np.arange(n) / SR
    f = midi_to_hz(midi)
    fund = np.sin(2 * np.pi * f * t) * np.exp(-t / max(dur * 0.9, 0.45))
    fund2 = np.sin(2 * np.pi * (f * 1.0025) * t + 0.3) * np.exp(-t / max(dur * 0.85, 0.4))
    tine = np.sin(2 * np.pi * (f * 3.0) * t) * np.exp(-t / 0.07) * 0.18
    warm2 = np.sin(2 * np.pi * (f * 2.0) * t) * np.exp(-t / 0.25) * 0.14
    atk = np.minimum(1.0, t / 0.008)
    rel = np.minimum(1.0, (dur - t) / 0.04)
    return (0.55 * fund + 0.35 * fund2 + tine + warm2) * atk * rel

def synth_pluck(midi, dur=0.28):
    n = int(dur * SR)
    t = np.arange(n) / SR
    f = midi_to_hz(midi)
    s1 = np.sin(2 * np.pi * f * t)
    s2 = np.sin(2 * np.pi * f * 2.0 * t) * np.exp(-t / 0.06) * 0.38
    s3 = np.sin(2 * np.pi * f * 3.0 * t) * np.exp(-t / 0.025) * 0.18
    env = np.minimum(1.0, t / 0.003) * np.exp(-t / 0.11)
    return (s1 + s2 + s3) * env

def synth_pad_chord(midis, dur):
    n = int(dur * SR)
    t = np.arange(n) / SR
    out = np.zeros(n)
    for m in midis:
        f = midi_to_hz(m)
        for det in (-0.003, 0.0, 0.003):
            out += np.sin(2 * np.pi * f * (1 + det) * t + rng.uniform(0, 6.28)) * 0.2
            out += np.sin(2 * np.pi * f * 2.0 * (1 + det) * t) * 0.04
    out /= max(1, len(midis))
    atk = np.minimum(1.0, t / 0.18)
    rel = np.minimum(1.0, (dur - t) / 0.25)
    return lp(out * atk * rel, 2400)

def synth_riser(dur):
    n = int(dur * SR)
    t = np.arange(n) / SR
    u = t / dur
    noise = rng.standard_normal(n)
    out = np.zeros(n)
    chunks = 24
    for c in range(chunks):
        i0 = int(c * n / chunks)
        i1 = int((c + 1) * n / chunks)
        frac = (c + 0.5) / chunks
        fc = 320.0 * (16.0 ** frac)
        seg = bp(noise[i0:i1], fc * 0.65, fc * 1.45, order=2)
        out[i0:i1] = seg * (frac ** 1.7)
    freq = 220.0 * (2.0 ** (2.0 * u))
    tone = np.sin(2 * np.pi * np.cumsum(freq) / SR) * (u ** 2.2) * 0.12
    return (out * 0.45 + tone) * np.minimum(1.0, (dur - t) / 0.02)

# ---------- Tactile SFX ----------
def sfx_lid_open(dur=0.95):
    n = int(dur * SR)
    t = np.arange(n) / SR
    u = t / dur
    # Silky machined-aluminum hinge glide + warm studio air bloom
    env = np.sin(np.pi * u) ** 1.2
    air = bp(rng.standard_normal(n), 320, 1900, order=2) * env * 0.22
    # Crisp magnetic unlatch micro-click at start
    latch = bp(rng.standard_normal(n), 2200, 6200) * np.exp(-t / 0.006) * 0.40
    # Warm harmonic wake swell
    f = 174.61 * (1.0 + 0.5 * (u ** 1.4))
    hum = np.sin(2 * np.pi * np.cumsum(f) / SR) * env * 0.16
    return air + latch + hum

def sfx_keyclick(pitch_scale=1.0):
    n = int(0.024 * SR)
    t = np.arange(n) / SR
    click = bp(rng.standard_normal(n), 2200 * pitch_scale, 6500 * pitch_scale) * np.exp(-t / 0.0035)
    thock = np.sin(2 * np.pi * 420 * pitch_scale * t) * np.exp(-t / 0.004) * 0.35
    return click * 0.65 + thock

def sfx_pop(midi=72):
    n = int(0.14 * SR)
    t = np.arange(n) / SR
    f = midi_to_hz(midi)
    freq = f * (1.0 + 0.35 * np.exp(-t / 0.012))
    sig = np.sin(2 * np.pi * np.cumsum(freq) / SR) * np.exp(-t / 0.045)
    spark = np.sin(2 * np.pi * f * 2.0 * t) * np.exp(-t / 0.02) * 0.25
    return (sig + spark) * np.minimum(1.0, t / 0.002)

def sfx_whoosh(dur=0.28, up=True):
    n = int(dur * SR)
    t = np.arange(n) / SR
    u = t / dur
    env = np.sin(np.pi * u) ** 1.4
    noise = rng.standard_normal(n)
    sig = bp(noise, 500, 3200 if up else 1600) * env
    f0, f1 = (280, 780) if up else (680, 260)
    f = f0 + (f1 - f0) * (u ** 1.2)
    tone = np.sin(2 * np.pi * np.cumsum(f) / SR) * env * 0.12
    return sig * 0.32 + tone

def sfx_stamp_slam():
    n = int(0.45 * SR)
    t = np.arange(n) / SR
    freq = 44.0 + 140.0 * np.exp(-t / 0.018)
    thud = np.sin(2 * np.pi * np.cumsum(freq) / SR) * np.exp(-t / 0.095)
    slap = bp(rng.standard_normal(n), 400, 3600) * np.exp(-t / 0.018) * 0.75
    bell = (np.sin(2 * np.pi * midi_to_hz(77) * t) + 0.5 * np.sin(2 * np.pi * midi_to_hz(84) * t)) * np.exp(-t / 0.22) * 0.28
    return np.tanh((thud * 1.15 + slap * 0.7 + bell) * 1.2)

def sfx_pen_write(dur=1.45):
    n = int(dur * SR)
    t = np.arange(n) / SR
    mod = 0.5 + 0.5 * np.sin(2 * np.pi * 6.5 * t) * np.sin(2 * np.pi * 2.3 * t + 0.6)
    noise = bp(rng.standard_normal(n), 1800, 5200)
    env = np.minimum(1.0, t / 0.08) * np.minimum(1.0, (dur - t) / 0.12)
    return noise * mod * env * 0.16

def sfx_tick_soft():
    n = int(0.018 * SR)
    t = np.arange(n) / SR
    return bp(rng.standard_normal(n), 3200, 7500) * np.exp(-t / 0.0025) * 0.45

def sfx_chime_chord(midis, dur=1.2):
    n = int(dur * SR)
    t = np.arange(n) / SR
    out = np.zeros(n)
    for idx, m in enumerate(midis):
        d = idx * 0.032
        tt = np.maximum(0.0, t - d)
        mask = t >= d
        f = midi_to_hz(m)
        note = (np.sin(2 * np.pi * f * tt) + 0.25 * np.sin(2 * np.pi * f * 2 * tt) * np.exp(-tt / 0.15)) * np.exp(-tt / 0.55)
        out[mask] += note[mask] * np.minimum(1.0, tt[mask] / 0.004)
    return out / max(1, len(midis)) * 1.35

# ---------- Build Arrangement (44 bars) ----------
drums = np.zeros((N, 2), dtype=np.float64)
music = np.zeros((N, 2), dtype=np.float64)
sfx   = np.zeros((N, 2), dtype=np.float64)
sidechain = np.ones(N, dtype=np.float64)

kick_sample = synth_kick()
clap_sample = synth_clap()
ch_sample = synth_hat(False)
oh_sample = synth_hat(True)
shaker_sample = synth_shaker()

CHORDS = [
    ([50, 57, 60, 64, 69], 38),  # Dm9
    ([46, 53, 57, 60, 65], 34),  # BbMaj7
    ([48, 53, 57, 60, 64], 41),  # FMaj7
    ([48, 55, 60, 62, 67], 36),  # Cadd9
]
ARPS = [
    [69, 72, 74, 76, 74, 72, 69, 67],
    [65, 69, 72, 74, 72, 69, 65, 62],
    [69, 72, 76, 77, 76, 72, 69, 65],
    [67, 72, 74, 79, 76, 74, 72, 67],
]

# Bar map (0..43):
# Bars 0-1:   3D Laptop Lid Open & Screen Wake Zoom-In (warm airy chords + crisp light groove)
# Bars 2-3:   Chaos Hook Cards + Build Riser into Bar 4 Drop
# Bars 4-5:   BEAT DROP! Composer Logo Slam (full groovy nu-disco!)
# Bars 6-7:   App Window Reveal
# Bars 8-13:  Brief Typing + Routing Slip + 4 Rule Chips
# Bars 14-19: 5,000-Dot 3D Audience Cloud
# Bars 20-25: Dual-Channel SMS/Email Copy + Live Name Switch + Go Checks
# Bars 26-28: Human Sign-Off Breakdown (tension + pen signature + riser into Bar 29!)
# Bar 29:     BIG STAMP SLAM & EXPLOSIVE CHORUS DROP!
# Bars 29-37: High-Octane Live Conveyor Climax
# Bars 38-39: 3-Beat Tagline Smash
# Bars 40-42: Clean Composer Hero Logo -> Smooth Pull-Back into Open 3D Laptop
# Bar 43:     Uplifting FMaj9 Final Resolution

for bar in range(TOTAL_BARS):
    t_bar = bar * BAR
    chord, bass_root = CHORDS[bar % 4]
    arp = ARPS[bar % 4]

    is_laptop_intro = bar in (0, 1)
    is_chaos_intro  = bar in (2, 3)
    is_intro        = bar in (0, 1, 2, 3)
    is_breakdown    = bar in (26, 27, 28)
    is_outro_end    = (bar == 43)
    is_climax       = (29 <= bar <= 37)
    is_energetic    = (14 <= bar <= 25) or (29 <= bar <= 42)

    # --- KICK + SIDECHAIN ---
    if not is_intro and not is_breakdown and not is_outro_end:
        for b in range(4):
            tk = t_bar + b * BEAT
            mix_mono(drums, tk, kick_sample, gain=0.82 if is_climax else 0.72)
            i0 = int(round(tk * SR))
            sc_len = int(0.16 * SR)
            if i0 < N:
                ln = min(sc_len, N - i0)
                tt = np.arange(ln) / SR
                duck = 1.0 - (0.38 if is_climax else 0.28) * np.exp(-tt / 0.055)
                sidechain[i0:i0 + ln] = np.minimum(sidechain[i0:i0 + ln], duck)
    elif is_laptop_intro:
        # Warm subtle pulse on bar 1 as screen wakes up
        if bar == 1:
            for b in (0, 2):
                mix_mono(drums, t_bar + b * BEAT, lp(kick_sample, 340), gain=0.40)
    elif is_chaos_intro:
        for b in (0, 2):
            mix_mono(drums, t_bar + b * BEAT, lp(kick_sample, 520), gain=0.52)
    elif is_breakdown and bar in (26, 27):
        mix_mono(drums, t_bar, lp(kick_sample, 320), gain=0.42)
        mix_mono(drums, t_bar + 2.5 * BEAT, lp(kick_sample, 280), gain=0.30)
    elif is_outro_end:
        mix_mono(drums, t_bar, kick_sample, gain=0.68)

    # --- CLAP / SNARE ---
    if not is_intro and not is_breakdown and not is_outro_end:
        for b in (1, 3):
            mix_mono(drums, t_bar + b * BEAT, clap_sample, gain=0.52 if is_climax else 0.42, pan=0.05)
    elif is_chaos_intro:
        for b in (1, 3):
            mix_mono(drums, t_bar + b * BEAT, hp(clap_sample, 1300), gain=0.28, pan=0.06)
    elif is_breakdown and bar in (26, 27):
        mix_mono(drums, t_bar + 2 * BEAT, hp(clap_sample, 1600), gain=0.30, pan=0.12)

    # --- HI-HATS & SHAKERS ---
    if not is_outro_end:
        for step in range(16):
            swing = 0.012 if (step % 2 == 1) else 0.0
            ts = t_bar + step * (BEAT * 0.25) + swing
            if is_laptop_intro:
                if bar == 1 and step % 2 == 0:
                    mix_mono(drums, ts, ch_sample, gain=0.11 + 0.04 * (step % 4 == 2), pan=-0.16)
            elif is_chaos_intro:
                if step % 2 == 0:
                    mix_mono(drums, ts, ch_sample, gain=0.16 + 0.05 * (step % 4 == 2), pan=-0.18)
            elif is_breakdown:
                if step in (0, 4, 8, 12):
                    mix_mono(drums, ts, ch_sample, gain=0.10, pan=-0.2)
            else:
                if step in (2, 6, 10, 14):
                    mix_mono(drums, ts, oh_sample if (step in (2, 10) and is_energetic) else ch_sample,
                             gain=0.22 if is_climax else 0.17, pan=-0.22)
                else:
                    vel = 0.13 if (step % 4 == 0) else 0.08
                    mix_mono(drums, ts, ch_sample, gain=vel, pan=0.18)
                if is_climax and step % 2 == 1:
                    mix_mono(drums, ts, shaker_sample, gain=0.12, pan=0.30 if (step % 4 == 1) else -0.30)

    # --- FUNKY OCTAVE BASSLINE ---
    if not is_breakdown and not is_outro_end and not is_laptop_intro:
        if is_chaos_intro:
            pattern = [(0, 0, 0.75), (6, 0, 0.5), (10, 12, 0.5)]
            g_b = 0.32
        else:
            pattern = [(0, 0, 0.65), (3, 12, 0.4), (6, 0, 0.6), (8, 0, 0.5), (10, 12, 0.45), (14, 7 if bar % 2 == 1 else 12, 0.45)]
            g_b = 0.46 if is_climax else 0.38
        for step, oct_off, db in pattern:
            tb = t_bar + step * (BEAT * 0.25)
            mix_mono(music, tb, synth_bass_note(bass_root + oct_off, db * BEAT), gain=g_b, pan=0.0)
    elif is_laptop_intro and bar == 1:
        mix_mono(music, t_bar, synth_bass_note(bass_root, BAR * 0.85), gain=0.24, pan=0.0)
    elif is_breakdown and bar == 26:
        mix_mono(music, t_bar, synth_bass_note(bass_root, BAR * 1.8), gain=0.30, pan=0.0)
    elif is_outro_end:
        mix_mono(music, t_bar, synth_bass_note(41, BAR * 1.15), gain=0.38, pan=0.0)

    # --- RHODES ELECTRIC PIANO CHORDS ---
    if is_outro_end:
        final_chord = [53, 57, 60, 64, 67, 72]
        for idx, m in enumerate(final_chord):
            mix_mono(music, t_bar + idx * 0.025, synth_rhodes_note(m, 2.5), gain=0.18, pan=-0.3 + 0.12 * idx)
    elif is_laptop_intro:
        mix_mono(music, t_bar, synth_pad_chord(chord, BAR * 1.05), gain=0.22, pan=0.0)
        if bar == 0:
            # Shimmering wake-up arpeggio chord as lid opens!
            for idx, m in enumerate(chord):
                mix_mono(music, t_bar + 0.45 + idx * 0.07, synth_rhodes_note(m + 12, 1.4), gain=0.13, pan=-0.35 + 0.17 * idx)
        else:
            for sb in (0.0, 2.0):
                for idx, m in enumerate(chord):
                    mix_mono(music, t_bar + sb * BEAT, synth_rhodes_note(m, 0.65 * BEAT), gain=0.13, pan=-0.3 + 0.15 * idx)
    elif is_breakdown:
        mix_mono(music, t_bar, synth_pad_chord(chord, BAR * 1.05), gain=0.30, pan=0.0)
        if bar == 26:
            for idx, m in enumerate(chord):
                mix_mono(music, t_bar + idx * 0.04, synth_rhodes_note(m, BAR * 0.9), gain=0.13, pan=-0.25 + 0.12 * idx)
    else:
        stab_beats = [0.0, 1.5, 2.75] if not is_chaos_intro else [0.0, 2.5]
        g_c = 0.13 if is_chaos_intro else (0.17 if is_climax else 0.14)
        for sb in stab_beats:
            dur_s = 0.65 * BEAT if sb == 0.0 else 0.45 * BEAT
            for idx, m in enumerate(chord):
                mix_mono(music, t_bar + sb * BEAT, synth_rhodes_note(m, dur_s),
                         gain=g_c, pan=-0.32 + 0.16 * idx)
        if is_energetic:
            mix_mono(music, t_bar, synth_pad_chord(chord[:4], BAR * 1.02), gain=0.13 if is_climax else 0.09, pan=0.0)

    # --- PLAYFUL PLUCK SYNTH ARPEGGIO / LEAD ---
    if is_energetic and not is_outro_end:
        active_steps = [0, 2, 3, 5, 6, 7] if is_climax else [0, 2, 4, 6]
        for st in active_steps:
            note = arp[st] + (12 if (is_climax and bar >= 33 and st in (2, 5)) else 0)
            pan = -0.35 if (st % 2 == 0) else 0.35
            mix_mono(music, t_bar + st * (BEAT * 0.5), synth_pluck(note, 0.24),
                     gain=0.15 if is_climax else 0.11, pan=pan)

    # --- RISERS BEFORE MAJOR DROPS ---
    if bar == 3:
        mix_mono(sfx, t_bar + 1.0 * BEAT, synth_riser(3.0 * BEAT), gain=0.55)
    if bar == 13:
        mix_mono(sfx, t_bar + 2.0 * BEAT, synth_riser(2.0 * BEAT), gain=0.38)
    if bar == 28:
        mix_mono(sfx, t_bar, synth_riser(BAR), gain=0.65)
    if bar == 37:
        mix_mono(sfx, t_bar + 2.0 * BEAT, synth_riser(2.0 * BEAT), gain=0.45)

# ---------- FRAME-SYNCED TACTILE SFX ----------
# Act 0: 3D Laptop Lid Open (0.35s) + Screen Wake Chime (1.15s) + Zoom-In Whoosh (2.2s)
mix_mono(sfx, 0.32, sfx_lid_open(1.05), gain=0.75)
mix_mono(sfx, 1.15, sfx_chime_chord([69, 72, 76, 81], 0.95), gain=0.36)
mix_mono(sfx, 2.35, sfx_whoosh(0.55, up=True), gain=0.34)

# Act 1A: 3 quick chaos cards pop on Bars 2-3 (4.20s, 5.16s, 6.13s)
for i, t_card in enumerate((2 * BAR + 0.33, 2 * BAR + 1.29, 3 * BAR + 0.32)):
    mix_mono(sfx, t_card, sfx_pop(65 + i * 3), gain=0.38, pan=-0.2 + 0.2 * i)

# Bar 4 (7.74s): COMPOSER LOGO DROP!
mix_mono(sfx, 4 * BAR, sfx_chime_chord([65, 69, 72, 76], 1.1), gain=0.48)
mix_mono(sfx, 4 * BAR, sfx_whoosh(0.26, up=True), gain=0.34)

# Bar 6 (11.61s): App window pops in
mix_mono(sfx, 6 * BAR, sfx_whoosh(0.24, up=True), gain=0.25)

# Act 2: Brief typing (Bars 8..10.6 -> 15.73s .. 20.4s)
t_type = 8 * BAR + 0.25
for k in range(38):
    mix_mono(sfx, t_type + k * 0.125, sfx_keyclick(0.92 + (k % 5) * 0.05), gain=0.19, pan=-0.12 + 0.06 * (k % 4))
# CTA button click
mix_mono(sfx, 10.6 * BAR + 0.25, sfx_pop(74), gain=0.38)

# Rule chips punch in on Bars 11..13
for idx, midi_n in enumerate((69, 72, 74, 77)):
    mix_mono(sfx, 11 * BAR + idx * (2 * BEAT), sfx_pop(midi_n), gain=0.44, pan=-0.3 + 0.2 * idx)

# Act 3: 5,000-dot cloud narrows on Bars 15..17
for idx, midi_n in enumerate((67, 70, 74, 79)):
    t_f = 15 * BAR + idx * (2 * BEAT)
    mix_mono(sfx, t_f, sfx_whoosh(0.22, up=True), gain=0.28)
    mix_mono(sfx, t_f, sfx_pop(midi_n), gain=0.40, pan=-0.2 + 0.15 * idx)
mix_mono(sfx, 17 * BAR + 2 * BEAT, sfx_chime_chord([69, 72, 76, 81], 0.9), gain=0.36)

# Act 4: Copy streaming soft receipt ticks (Bars 20..23)
for k in range(28):
    mix_mono(sfx, 20 * BAR + 0.35 + k * 0.22, sfx_tick_soft(), gain=0.16, pan=-0.22 if k % 2 == 0 else 0.22)
# 4 Go validation green ticks on Bar 24
for idx, midi_n in enumerate((72, 76, 79, 84)):
    mix_mono(sfx, 24 * BAR + idx * BEAT, sfx_pop(midi_n), gain=0.40, pan=-0.15 + 0.1 * idx)

# Act 5: Pen signature (Bar 28) + BIG STAMP SLAM (Bar 29 = 56.13s)
mix_mono(sfx, 28 * BAR + 0.15, sfx_pen_write(1.55), gain=0.85, pan=0.15)
mix_mono(sfx, 29 * BAR, sfx_stamp_slam(), gain=0.95)

# Act 6: Conveyor 429 pause (Bar 33.5) / resume (Bar 34.5) + BİTTİ chimes (Bars 36, 36.75, 37)
mix_mono(sfx, 33 * BAR + 2 * BEAT, sfx_pop(62), gain=0.42, pan=-0.25)
mix_mono(sfx, 34 * BAR + 2 * BEAT, sfx_pop(77), gain=0.44, pan=-0.25)
mix_mono(sfx, 36 * BAR, sfx_chime_chord([72, 76, 79], 0.7), gain=0.34, pan=0.25)
mix_mono(sfx, 36 * BAR + 3 * BEAT, sfx_chime_chord([74, 77, 81], 0.7), gain=0.36, pan=-0.25)
mix_mono(sfx, 37 * BAR, sfx_chime_chord([69, 72, 76, 81, 84], 1.3), gain=0.46)

# Act 7: Finale 3-beat tagline pops (Bars 38..39) + Laptop pull-out whoosh (Bar 41) + Final chime (Bar 43)
mix_mono(sfx, 38 * BAR, sfx_whoosh(0.24, up=True), gain=0.30)
mix_mono(sfx, 38 * BAR, sfx_pop(72), gain=0.36)
mix_mono(sfx, 38 * BAR + 2 * BEAT, sfx_pop(76), gain=0.38)
mix_mono(sfx, 39 * BAR, sfx_pop(81), gain=0.45)
mix_mono(sfx, 41 * BAR, sfx_whoosh(0.50, up=False), gain=0.30)
mix_mono(sfx, 43 * BAR, sfx_chime_chord([65, 69, 72, 76, 79, 84], 2.4), gain=0.48)

# ---------- Mix, Sidechain, Stereo Space & Master ----------
music_sc = music * sidechain[:, None]
mix = drums * 0.92 + music_sc * 0.92 + sfx * 0.95

wet_src = music_sc * 0.45 + sfx * 0.35
reverb = np.zeros_like(mix)
for delay_ms, gain_l, gain_r in ((37, 0.14, 0.05), (71, 0.05, 0.12), (118, 0.08, 0.07), (183, 0.05, 0.06)):
    d = int(delay_ms * 0.001 * SR)
    reverb[d:, 0] += wet_src[:-d, 0] * gain_l
    reverb[d:, 1] += wet_src[:-d, 1] * gain_r
reverb[:, 0] = lp(reverb[:, 0], 5200, order=2)
reverb[:, 1] = lp(reverb[:, 1], 5200, order=2)
mix += reverb * 0.65

fade_n = int(0.8 * SR)
mix[-fade_n:] *= np.linspace(1.0, 0.0, fade_n)[:, None]

mix = np.tanh(mix * 1.18)
peak = np.max(np.abs(mix))
if peak > 0:
    mix = mix / peak * 0.89

os.makedirs("promo", exist_ok=True)
out_wav = "promo/soundtrack.wav"
pcm = np.int16(np.clip(mix * 32767.0, -32768, 32767))
wavfile.write(out_wav, SR, pcm)
print(f"Wrote {out_wav}: {DURATION:.1f}s, 48kHz stereo, {os.path.getsize(out_wav) // 1024} KB")
