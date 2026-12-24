import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';
import Mini from './Mini.svelte';
import { connect } from './lib/api';
import { start } from './lib/store.svelte';

const mini = new URLSearchParams(location.search).has('mini');
await connect();
await start();
mount(mini ? Mini : App, { target: document.getElementById('app')! });
