import { createApp } from 'vue'
import App from './App.vue'
import { loadLook } from './look'
import { stack } from './stack'
import './style.css'

// Colours and language come first, so the page does not change under the visitor.
void loadLook().finally(() => createApp(App).directive('stack', stack).mount('#app'))
