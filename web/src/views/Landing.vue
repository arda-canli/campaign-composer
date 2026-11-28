<script setup lang="ts">
// The public front page (FE8, D-014, D-019): the approved landing mock as the app's `/`. A
// scroll-scrubbed story of one campaign, then the guarantees and how it works. "Open the app" goes to
// /app, where the guard sends a visitor who is signed out to sign-in. Everything it shows is example
// data and says so; nothing here talks to the backend.
import { RouterLink } from 'vue-router'
import BrandMark from '@/components/BrandMark.vue'
import LocaleSwitch from '@/components/LocaleSwitch.vue'
import LandingGuarantees from '@/landing/LandingGuarantees.vue'
import LandingHow from '@/landing/LandingHow.vue'
import LandingStory from '@/landing/LandingStory.vue'
import { useLayout } from '@/landing/layout'
import { m } from '@/landing/messages'
import '@/landing/landing.css'

const { cine, settled } = useLayout()
</script>

<template>
  <div class="lp" :class="{ 'lp--cine': cine }">
    <div class="dp-grain" aria-hidden="true"></div>
    <a class="dp-skip" href="#main">{{ m().skip }}</a>

    <header class="lp-top">
      <!-- The brand is not a link: this is the top of the page, and the first thing to tab to is the way in. -->
      <span class="dp-brand"><BrandMark /><span class="dp-brand__word">Composer</span></span>
      <RouterLink class="dp-btn dp-btn--primary dp-btn--sm lp-open" :to="{ name: 'campaigns' }">{{ m().openApp }}<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></RouterLink>
      <nav class="lp-nav" :aria-label="m().nav.label">
        <a href="#story">{{ m().nav.story }}</a>
        <a href="#guarantees">{{ m().nav.guarantees }}</a>
        <a href="#how">{{ m().nav.how }}</a>
      </nav>
      <LocaleSwitch class="lp-locale" />
    </header>

    <main id="main">
      <LandingStory :cine="cine" :settled="settled" />
      <LandingGuarantees />
      <LandingHow />

      <section class="lp-cta" aria-labelledby="h-cta">
        <div class="lp-cta__in dp-stage">
          <div>
            <p class="dp-eyebrow">{{ m().cta.eyebrow }}</p>
            <h2 id="h-cta" class="lp-h2">{{ m().cta.title }}</h2>
            <p>{{ m().cta.body }}</p>
            <div class="lp-ctas">
              <RouterLink class="dp-btn dp-btn--primary dp-btn--lg" :to="{ name: 'campaigns' }">{{ m().openApp }}<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i></RouterLink>
            </div>
          </div>
          <span class="dp-llm dp-llm--mock"><i class="dp-ico dp-ico--spark" aria-hidden="true"></i>{{ m().cta.mock }}</span>
        </div>
      </section>
    </main>

    <footer class="dp-foot lp-foot">
      <p>Composer · Daylight Press</p>
      <p>{{ m().footer.example }}</p>
    </footer>
  </div>
</template>
