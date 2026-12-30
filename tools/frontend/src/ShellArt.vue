<script setup lang="ts">
defineProps<{current:string}>()
</script>
<template>
<svg class="shell-art" aria-hidden="true" viewBox="0 0 210 190" fill="none" preserveAspectRatio="xMidYMax meet">
 <defs>
  <pattern id="shell-dots" width="11" height="11" patternUnits="userSpaceOnUse"><circle cx="1" cy="1" r=".7" fill="currentColor" opacity=".32"/></pattern>
  <radialGradient id="shell-disappear"><stop stop-color="#fff"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></radialGradient>
  <mask id="shell-fade"><ellipse cx="105" cy="100" rx="120" ry="95" fill="url(#shell-disappear)"/></mask>
  <g id="shell-rack" stroke="currentColor" stroke-width=".95" stroke-linejoin="round">
   <path d="M0 0 48-23 96 0V15L48 38 0 15Z" fill="var(--bg)"/>
   <path d="M0 0 48 23 96 0 48-23Z" fill="var(--surface)"/>
   <path d="M48 23 96 0V15L48 38Z" fill="currentColor" fill-opacity=".13"/>
   <path d="M7 11 28 21m-21-7 21 10" stroke-width="1.4"/>
   <circle cx="39" cy="26" r="1.7" stroke="none" fill="currentColor"/>
  </g>
 </defs>
 <g mask="url(#shell-fade)"><path fill="url(#shell-dots)" d="M0 0H210V190H0z"/><path d="M-15 69 201 173M-15 88 201 192M0 179 212 77M0 198 212 96M0 154 212 52M-15 44 201 148" stroke="currentColor" stroke-width=".65" opacity=".4"/></g>
 <g v-if="current!=='/'"  opacity=".66"><use href="#shell-rack" x="57" y="112"/></g>
<g stroke="currentColor" stroke-width="1.15" stroke-linejoin="round" stroke-linecap="round" opacity=".66">
<defs>
 <g id="shell-crate" stroke-width="1">
  <path fill="var(--surface)" d="M0-23 19-14 19 6 0 15-19 6-19-14Z"/>
  <path fill="var(--bg)" d="M-19-14 0-5V15L-19 6Z"/>
  <path fill="currentColor" fill-opacity=".14" d="M0-5 19-14V6L0 15Z"/>
  <path d="M-15-9V4M-11-7V6M-7-5V8M-3-3V10M4-3V10M15-9V4M10-8V10" stroke-width=".85"/>
 </g>
 <g id="shell-dial"><circle r="4" fill="var(--surface)"/><circle r="1" fill="currentColor" stroke="none"/></g>
</defs>
<g v-if="current==='/'" stroke="none"><g transform="translate(57 66)">
 <use href="#shell-rack" y="46"/><use href="#shell-rack" y="23"/><use href="#shell-rack"/>
 <path fill="currentColor" d="m40-1 14-7 7 3-13 2 6 3-18 8 9-7z"/>
 </g>
 </g>
<g v-else-if="current==='/platforms'" transform="translate(105 77)">
 <circle r="32" fill="var(--surface)"/><ellipse rx="14" ry="32"/>
 <path d="M-32 0H32M-27-17Q0-10 27-17M-27 17Q0 10 27 17"/>
 <g transform="translate(22 14)"><path fill="var(--bg)" d="M-10-8-3 21 2 11 12 22 18 16 8 6 20 2Z"/></g>
</g>
<g v-else-if="current==='/docker'" transform="translate(105 86)">
 <use href="#shell-crate" y="-6"/><use href="#shell-crate" x="-22" y="5"/><use href="#shell-crate" x="22" y="5"/>
 <use href="#shell-crate" y="16"/><use href="#shell-crate" y="-8"/>
</g>
<g v-else-if="current==='/settings?tab=services'" transform="translate(105 73)">
 <path d="M-23 8V29M0 8V38M23 8V29" stroke-dasharray="3 4"/>
 <rect x="-31" y="-23" width="62" height="48" rx="7" fill="var(--surface)"/>
 <path d="M-21-12h42M-21 1h42M-21 14h42"/>
 <use href="#shell-dial" x="-9" y="-12"/><use href="#shell-dial" x="12" y="1"/><use href="#shell-dial" x="-3" y="14"/>
</g>
<g v-else-if="current==='/settings?tab=firewall'" transform="translate(105 75)">
 <path d="M0-33 Q13-23 28-21V-2Q28 24 0 37Q-28 24-28-2V-21Q-13-23 0-33Z" fill="var(--surface)"/>
 <path d="M0-26Q10-19 22-16V-2Q22 19 0 30Q-22 19-22-2V-16Q-10-19 0-26Z" fill="currentColor" fill-opacity=".055"/>
 <path d="M-11 0-3 8 12-7" stroke-width="2.5"/>
</g>
<g v-else-if="current==='/settings?tab=events'" transform="translate(105 74)">
 <rect x="-36" y="-24" width="72" height="48" rx="5" fill="var(--surface)"/>
 <path d="M-6 24V33H6V24M-16 34H16M-30 2H-18L-12-6-4 14 4-15 13 6 19 0H30" stroke-width="1.7"/>
</g>
<g v-else-if="current==='/settings'" transform="translate(105 76)">
 <path fill="var(--surface)" d="M-6-32H6L8-25 13-22 21-25 25-21 22-13 25-8 32-6V6L25 8 22 13 25 21 21 25 13 22 8 25 6 32H-6L-8 25-13 22-21 25-25 21-22 13-25 8-32 6V-6L-25-8-22-13-25-21-21-25-13-22-8-25Z"/>
 <circle r="15" fill="currentColor" fill-opacity=".09"/><circle r="10" fill="var(--bg)"/>
</g>
<g v-else-if="current==='/updates'" transform="translate(105 80)">
 <path fill="var(--surface)" d="M-29-4 0-34 29-4H13V17H-13V-4Z"/>
 <path d="M-13 23H13M-13 29H13M0-24V9" stroke-dasharray="3 4"/>
</g>
<g v-else transform="translate(105 77)">
  <circle r="32" fill="var(--surface)"/><circle cy="-9" r="10"/><path d="M-21 21Q-21 4 0 4T21 21"/>
 </g>
</g>
</svg>
</template>
