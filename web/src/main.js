import { createApp } from 'vue'
import { createRouter, createWebHashHistory } from 'vue-router'
import App from './App.vue'
import GraphView from './views/GraphView.vue'
import ManageView from './views/ManageView.vue'
import './style.css'

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', name: 'graph', component: GraphView },
    { path: '/manage', name: 'manage', component: ManageView }
  ]
})

createApp(App).use(router).mount('#app')
