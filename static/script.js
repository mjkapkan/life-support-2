document.addEventListener('DOMContentLoaded', () => {
    const temperatureDisplay = document.getElementById('temperatureDisplay');
    const lastUpdatedDisplay = document.getElementById('lastUpdated');
    const resolutionRadios = document.querySelectorAll('input[name="resolution"]');

    // Chart.js setup
    const ctx = document.getElementById('temperatureChart').getContext('2d');
    const temperatureChart = new Chart(ctx, {
        type: 'line',
        data: {
            labels: [],
            datasets: [{
                label: 'Temperature (°C)',
                data: [],
                borderColor: 'rgb(75, 192, 192)',
                tension: 0.1,
                fill: false
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            scales: {
                x: {
                    type: 'time',
                    time: {
                        unit: 'minute' // Will be updated dynamically
                    },
                    title: {
                        display: true,
                        text: 'Time'
                    }
                },
                y: {
                    title: {
                        display: true,
                        text: 'Temperature (°C)'
                    }
                }
            }
        }
    });

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            // If the backend returns an error message in the JSON, display it.
            // But don't treat a 200 OK with an error field as a hard HTTP error.
            if (!response.ok) {
                 // For true HTTP errors (e.g., 404, 500 without JSON payload)
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const data = await response.json();
            if (data && data.error) {
                 // Backend returned 200 OK, but with an error message
                 throw new Error(data.error);
            }
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedDisplay.textContent = `Last updated: ${new Date().toLocaleTimeString()}`;
                temperatureDisplay.classList.remove('text-danger');
            } else {
                throw new Error('Invalid temperature data received.');
            }
        } catch (error) {
            console.error('Failed to fetch current temperature:', error);
            temperatureDisplay.textContent = 'Err';
            temperatureDisplay.classList.add('text-danger');
            lastUpdatedDisplay.textContent = `Last updated: ${new Date().toLocaleTimeString()} (Error: ${error.message})`;
        }
    }

    async function fetchAndRenderHistory() {
        const selectedResolution = document.querySelector('input[name="resolution"]:checked').value;
        const endTime = new Date();
        let startTime = new Date();

        switch (selectedResolution) {
            case 'minute': // Last 60 minutes
                startTime.setMinutes(endTime.getMinutes() - 60);
                temperatureChart.options.scales.x.time.unit = 'minute';
                break;
            case 'hour': // Last 24 hours
                startTime.setHours(endTime.getHours() - 24);
                temperatureChart.options.scales.x.time.unit = 'hour';
                break;
            case 'day': // Last 7 days
                startTime.setDate(endTime.getDate() - 7);
                temperatureChart.options.scales.x.time.unit = 'day';
                break;
            case 'month': // Last month (approx 30 days)
                startTime.setMonth(endTime.getMonth() - 1);
                temperatureChart.options.scales.x.time.unit = 'day';
                break;
            default: // Default to last hour
                startTime.setHours(endTime.getHours() - 1);
                temperatureChart.options.scales.x.time.unit = 'minute';
        }

        // Ensure dates are sent as ISO strings (UTC)
        const url = `/api/history?resolution=${selectedResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const historyData = await response.json();
            
            // Check if backend returned an error message in JSON even with 200 OK
            if (historyData && historyData.error) {
                throw new Error(historyData.error);
            }

            const labels = historyData.map(d => new Date(d.timestamp * 1000));
            const data = historyData.map(d => d.temperature);

            temperatureChart.data.labels = labels;
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();

        } catch (error) {
            console.error('Failed to fetch history data:', error);
            // Display error in a user-friendly way if needed, e.g., on the chart itself.
            // For now, just log to console.
        }
    }

    // Initial fetch for current temperature and history
    fetchTemperature();
    fetchAndRenderHistory(); // Call once immediately

    // Fetch current temperature every 10 seconds (matches backend ticker)
    setInterval(fetchTemperature, 10000);
    // Fetch and render history every 30 seconds
    setInterval(fetchAndRenderHistory, 30000);

    // Add event listeners for resolution changes
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', fetchAndRenderHistory);
    });
});
