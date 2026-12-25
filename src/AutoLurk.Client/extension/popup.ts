import { mount } from 'svelte';
import '../src/app.css';
import Popup from './Popup.svelte';

mount(Popup, { target: document.getElementById('app')! });
