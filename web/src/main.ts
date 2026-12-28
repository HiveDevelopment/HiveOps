import { createApp } from 'vue'
import { startAddresses } from './address'
import App from './App.vue'
import { loadLook } from './look'
import { reveal } from './reveal'
import { stack } from './stack'
import './style.css'

startAddresses()
// Colours and language come first, so the page does not change under the visitor.
void loadLook().finally(() => createApp(App).directive('stack', stack).directive('reveal', reveal).mount('#app'))
