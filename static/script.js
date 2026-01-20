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
                        unit: 'minute', // Will be updated dynamically
                        parser: 'iso' // Data is already ISO format, no need for complex parsing
                    },
                    adapters: {
                        date: {
                            // Tell Chart.js that input timestamps are UTC
                            // and it should display them in the local timezone.
                            // This is handled by chartjs-adapter-date-fns and its options.
                        }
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
            },
            plugins: {
                tooltip: {
                    callbacks: {
                        title: function(context) {
                            // Ensure tooltip title also displays in local time
                            return new Date(context[0].parsed.x).toLocaleString();
                        }
                    }
                }
            }
        }
    });

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const data = await response.json();
            if (data && data.error) {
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
        const selectedFrontendResolution = document.querySelector('input[name="resolution"]:checked').value;
        const endTime = new Date(); // Always current time
        let startTime = new Date();
        let apiResolution = selectedFrontendResolution; // Default API resolution

        // Determine startTime and API resolution based on frontend selection
        switch (selectedFrontendResolution) {
            case 'minute': // Last 60 minutes, 3-min granularity
                startTime.setMinutes(endTime.getMinutes() - 60);
                temperatureChart.options.scales.x.time.unit = 'minute';
                apiResolution = 'minute'; // Backend will handle 3-min aggregation for 'minute'
                break;
            case 'hour': // Last 24 hours, hour granularity
                startTime.setHours(endTime.getHours() - 24);
                temperatureChart.options.scales.x.time.unit = 'hour';
                apiResolution = 'hour';
                break;
            case 'day': // Last 7 days, hour granularity
                startTime.setDate(endTime.getDate() - 7);
                temperatureChart.options.scales.x.time.unit = 'hour'; // Chart unit is still 'hour' for daily view
                apiResolution = 'hour'; // Backend aggregates by hour for this range
                break;
            case 'month': // Last month (approx 30 days), day granularity
                startTime.setMonth(endTime.getMonth() - 1); // Set to 1 month ago
                temperatureChart.options.scales.x.time.unit = 'day';
                apiResolution = 'day'; // Backend aggregates by day for this range
                break;
            default: // Default to last hour, minute granularity
                startTime.setHours(endTime.getHours() - 1);
                temperatureChart.options.scales.x.time.unit = 'minute';
                apiResolution = 'minute';
        }

        // Ensure dates are sent as ISO strings (UTC)
        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const historyData = await response.json();
            
            if (historyData && historyData.error) {
                throw new Error(historyData.error);
            }

            const labels = historyData.map(d => new Date(d.timestamp * 1000)); // Timestamps are UTC
            const data = historyData.map(d => d.temperature);

            temperatureChart.data.labels = labels;
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();

        } catch (error) {
            console.error('Failed to fetch history data:', error);
            // Optionally display an error message on the chart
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