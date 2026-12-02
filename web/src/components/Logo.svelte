<script lang="ts">
  import logo from '../assets/logo.png'
  let { size = 26 }: { size?: number } = $props()
</script>

<img src={logo} width={size} height={size} alt="" aria-hidden="true" draggable="false" style="display:block;flex:none" />
