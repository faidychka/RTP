'use strict';
// Loaded in <head> so that the chosen design is there before the first paint.
const LOOK = {
  themes: { dark: 'Графит', 'violet-dark': 'Фиолетовая', 'google-dark': 'Google', midnight: 'Полночь', ocean: 'Океан', forest: 'Лес', sunset: 'Закат', rose: 'Роза', ruby: 'Рубин', amber: 'Янтарь', north: 'Север', 'night-violet': 'Ночь', oled: 'OLED', coffee: 'Кофе', neon: 'Неон', cyber: 'Кибер', slate: 'Сланец', light: 'Светлая', google: 'Google светлая', snow: 'Снег', mint: 'Мята', sky: 'Небо', peach: 'Персик', sakura: 'Сакура', sand: 'Песок' },
  get style() { return localStorage.style === 'remna' ? 'remna' : 'amethyst'; },
  get theme() { return this.themes[localStorage.theme] ? localStorage.theme : 'dark'; },
  apply() {
    const root = document.documentElement;
    root.dataset.style = this.style;
    root.dataset.theme = this.theme;
    if (this.style !== 'remna' || document.getElementById('remna-extra')) return;
    const l = document.createElement('link');
    l.id = 'remna-extra'; l.rel = 'stylesheet'; l.href = 'https://fonts.googleapis.com/css2?family=Montserrat:wght@400;500;600;700&family=Fira+Mono:wght@400;500;700&display=swap';
    document.head.append(l);
  },
  set(k, v) { localStorage[k] = v; this.apply(); },
};
LOOK.apply();
