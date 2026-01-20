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
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const data = await response.json();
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
            lastUpdatedDisplay.textContent = `Last updated: ${new Date().toLocaleTimeString()} (Error)`;
        }
    }

    async function fetchAndRenderHistory() {
        const selectedResolution = document.querySelector('input[name="resolution"]:checked').value;
        const endTime = new Date();
        let startTime = new Date();

        switch (selectedResolution) {
            case 'minute':
                startTime.setHours(endTime.getHours() - 1); // Last hour for minute resolution
                temperatureChart.options.scales.x.time.unit = 'minute';
                break;
            case 'hour':
                startTime.setDate(endTime.getDate() - 7); // Last 7 days for hour resolution
                temperatureChart.options.scales.x.time.unit = 'hour';
                break;
            case 'day':
                startTime.setMonth(endTime.getMonth() - 1); // Last month for day resolution
                temperatureChart.options.scales.x.time.unit = 'day';
                break;
            default:
                startTime.setHours(endTime.getHours() - 1);
                temperatureChart.options.scales.x.time.unit = 'minute';
        }

        const url = `/api/history?resolution=${selectedResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const historyData = await response.json();
            
            const labels = historyData.map(d => new Date(d.timestamp * 1000));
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
    fetchAndRenderHistory();

    // Fetch current temperature every 5 seconds
    setInterval(fetchTemperature, 5000);
    // Fetch and render history every 30 seconds
    setInterval(fetchAndRenderHistory, 30000);

    // Add event listeners for resolution changes
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', fetchAndRenderHistory);
    });
});