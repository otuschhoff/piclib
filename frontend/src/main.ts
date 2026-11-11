import { mount, tick } from 'svelte';
import App from './App.svelte';
import './style.css';

const target = document.getElementById('app');
if (!target) {
  throw new Error('Piclib application mount element is missing');
}

mount(App, { target });

if (new URLSearchParams(window.location.search).get('host') === 'wails') {
  try {
    await tick();
    const { Events } = await import('@wailsio/runtime');
    await Events.Emit('piclib:bootstrap-ready', document.querySelector('h1')?.textContent);
  } catch (error) {
    console.error('Piclib native bootstrap failed', error);
    const message = document.createElement('p');
    message.setAttribute('role', 'alert');
    message.textContent = 'Native startup failed. See the application log for details.';
    target.appendChild(message);
  }
}
