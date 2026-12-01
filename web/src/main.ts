import '@fontsource-variable/geist'
import './app.css'
import { mount } from 'svelte'
import App from './App.svelte'

const target = document.getElementById('app')
if (!target) throw new Error('#app ontbreekt')

export default mount(App, { target })
