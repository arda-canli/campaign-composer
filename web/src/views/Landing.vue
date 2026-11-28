<script setup lang="ts">
// The public front page (FE8, D-014, D-019): the approved landing mock as the app's `/`. A
// scroll-scrubbed story of one campaign, then the guarantees and how it works. "Open the app" goes to
// /app, where the guard sends a visitor who is signed out to sign-in. Everything it shows is example
// data and says so; nothing here talks to the backend.
import { RouterLink } from 'vue-router'
import LocaleSwitch from '@/components/LocaleSwitch.vue'
import LandingGuarantees from '@/landing/LandingGuarantees.vue'
import LandingHow from '@/landing/LandingHow.vue'
import LandingStory from '@/landing/LandingStory.vue'
import { useLayout } from '@/landing/layout'
import '@/landing/landing.css'

const { cine, settled } = useLayout()
</script>

<template>
  <div class="lp" :class="{ 'lp--cine': cine }">
    <div class="dp-grain" aria-hidden="true"></div>
    <a class="dp-skip" href="#main">Skip to the content</a>

    <header class="lp-top">
      <!-- The brand is not a link: this is the top of the page, and the first thing to tab to is the way in. -->
      <span class="dp-brand"><i class="dp-brand__dot" aria-hidden="true"></i><span class="dp-brand__word">Composer</span></span>
      <RouterLink class="dp-btn dp-btn--primary dp-btn--sm lp-open" :to="{ name: 'campaigns' }">Open the app<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></RouterLink>
      <nav class="lp-nav" aria-label="Page">
        <a href="#story">The story</a>
        <a href="#guarantees">Guarantees</a>
        <a href="#how">How it works</a>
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
            <p class="dp-eyebrow">Inside the app</p>
            <h2 id="h-cta" class="lp-h2">Run this campaign yourself.</h2>
            <p>The app plays the same story on real screens: compose, review, approve, watch it send. Example data; nothing reaches a real person.</p>
            <div class="lp-ctas">
              <RouterLink class="dp-btn dp-btn--primary dp-btn--lg" :to="{ name: 'campaigns' }">Open the app<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i></RouterLink>
            </div>
          </div>
          <span class="dp-llm dp-llm--mock"><i class="dp-ico dp-ico--spark" aria-hidden="true"></i>mock LLM when no API key is set</span>
        </div>
      </section>
    </main>

    <footer class="dp-foot lp-foot">
      <p>Composer · Daylight Press</p>
      <p>Example data. Names, numbers and customers are invented.</p>
    </footer>
  </div>
</template>
