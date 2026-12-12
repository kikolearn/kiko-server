// The tour page: a map of the places, the phone's position, distances, and the position sent
// with "I'm here". Works without this file too (then only code words open a stop).
(function () {
  // Leaflet reads a string popup as HTML, so names (written by teachers and their AI assistants)
  // go in as plain text: an element whose textContent is the name.
  function asText(text) {
    var span = document.createElement('span');
    span.textContent = text;
    return span;
  }
  var places = JSON.parse(document.getElementById('tour-places').textContent);
  var here = null;
  var map = null;
  var me = null;
  if (window.L && document.getElementById('map')) {
    map = L.map('map');
    L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 19, attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors'
    }).addTo(map);
    var bounds = [];
    places.forEach(function (p) {
      var marker = L.circleMarker([p.lat, p.lng], {
        radius: p.meeting ? 7 : 10, color: p.reached ? '#137a3b' : (p.meeting ? '#5d6677' : '#2f5bea'), fillOpacity: 0.6
      }).addTo(map).bindPopup(asText(p.name));
      bounds.push([p.lat, p.lng]);
    });
    if (bounds.length) map.fitBounds(bounds, { padding: [30, 30] });
  }
  function metres(aLat, aLng, bLat, bLng) {
    var r = Math.PI / 180, dLat = (bLat - aLat) * r, dLng = (bLng - aLng) * r;
    var h = Math.sin(dLat / 2) * Math.sin(dLat / 2) + Math.cos(aLat * r) * Math.cos(bLat * r) * Math.sin(dLng / 2) * Math.sin(dLng / 2);
    return 2 * 6371000 * Math.asin(Math.sqrt(h));
  }
  function show() {
    document.querySelectorAll('[data-stop]').forEach(function (card) {
      var pill = card.querySelector('.distance');
      if (pill && here) {
        var m = metres(here.lat, here.lng, parseFloat(card.dataset.lat), parseFloat(card.dataset.lng));
        pill.textContent = m < 1000 ? Math.round(m) + ' m' : (m / 1000).toFixed(1) + ' km';
      }
      card.querySelectorAll('input[name=lat]').forEach(function (i) { i.value = here ? here.lat : ''; });
      card.querySelectorAll('input[name=lng]').forEach(function (i) { i.value = here ? here.lng : ''; });
    });
  }
  var where = document.getElementById('where');
  if (navigator.geolocation) {
    navigator.geolocation.watchPosition(function (pos) {
      here = { lat: pos.coords.latitude, lng: pos.coords.longitude };
      if (where) where.textContent = 'Your position is on the map (accurate to about ' + Math.round(pos.coords.accuracy) + ' m).';
      if (map) {
        if (!me) me = L.circleMarker([here.lat, here.lng], { radius: 6, color: '#b3261e', fillOpacity: 1 }).addTo(map).bindPopup('You');
        else me.setLatLng([here.lat, here.lng]);
      }
      show();
    }, function () {
      if (where) where.textContent = 'Your phone is not sharing where you are. Use the code words instead.';
    }, { enableHighAccuracy: true, maximumAge: 10000 });
  } else if (where) {
    where.textContent = 'This browser can’t tell where you are. Use the code words instead.';
  }
  // A stop card swapped in by htmx needs the position too.
  document.body.addEventListener('htmx:afterSwap', show);
  document.body.addEventListener('stop-reached', function (e) {
    var n = e.detail && (e.detail.value !== undefined ? e.detail.value : e.detail);
    var el = document.getElementById('reached-count');
    if (el && typeof n === 'number') el.textContent = n;
  });
})();
