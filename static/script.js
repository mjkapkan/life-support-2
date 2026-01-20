document.addEventListener('DOMContentLoaded', () => {
    const temperatureDisplay = document.getElementById('temperatureDisplay');
    const lastUpdatedDisplay = document.getElementById('lastUpdated');
    const connectionStatus = document.getElementById('connectionStatus'); // New UI element
    const resolutionRadios = document.querySelectorAll('input[name="resolution"]');
    const startDateInput = document.getElementById('startDate');
    const endDateInput = document.getElementById('endDate');
    const applyDateRangeButton = document.getElementById('applyDateRange');

    // Helper to format a Date object
    function formatLocalDateTime(date) {
        const year = date.getFullYear();
        const month = (date.getMonth() + 1).toString().padStart(2, '0');
        const day = date.getDate().toString().padStart(2, '0');
        const hours = date.getHours().toString().padStart(2, '0');
        const minutes = date.getMinutes().toString().padStart(2, '0');
        return `${year}-${month}-${day}T${hours}:${minutes}`;
    }

    // Determine Chart Colors based on dark mode preference
    const isDarkMode = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
    const gridColor = isDarkMode ? 'rgba(255, 255, 255, 0.1)' : 'rgba(0, 0, 0, 0.05)';
    const textColor = isDarkMode ? '#98989d' : '#8e8e93';

    // Chart.js setup
    const ctx = document.getElementById('temperatureChart').getContext('2d');
    
    // Gradient fill for the chart (Modern trend)
    const gradient = ctx.createLinearGradient(0, 0, 0, 400);
    gradient.addColorStop(0, 'rgba(0, 122, 255, 0.5)');
    gradient.addColorStop(1, 'rgba(0, 122, 255, 0.0)');

    const temperatureChart = new Chart(ctx, {
        type: 'line',
        data: {
            labels: [],
            datasets: [{
                label: 'Temperature',
                data: [],
                borderColor: '#007aff', // iOS Blue
                backgroundColor: gradient,
                borderWidth: 2,
                pointRadius: 0, // Cleaner look without dots everywhere
                pointHoverRadius: 4,
                tension: 0.4, // Smooth curve (Bézier)
                fill: true
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            interaction: {
                mode: 'index',
                intersect: false,
            },
            plugins: {
                legend: { display: false }, // Hide legend to save space
                tooltip: {
                    backgroundColor: isDarkMode ? '#1c1c1e' : '#ffffff',
                    titleColor: isDarkMode ? '#fff' : '#000',
                    bodyColor: isDarkMode ? '#fff' : '#000',
                    borderColor: 'rgba(0,0,0,0.1)',
                    borderWidth: 1,
                    padding: 10,
                    callbacks: {
                        title: function(context) {
                            return new Date(context[0].parsed.x).toLocaleString(undefined, {
                                month: 'short', day: 'numeric', hour: '2-digit', minute:'2-digit'
                            });
                        },
                        label: function(context) {
                            return ` ${context.parsed.y.toFixed(1)} °C`;
                        }
                    }
                }
            },
            scales: {
                x: {
                    type: 'time',
                    time: { unit: 'minute', parser: 'iso' },
                    adapters: { date: { zone: 'UTC' } },
                    grid: { display: false, drawBorder: false }, // Cleaner look
                    ticks: { 
                        color: textColor,
                        maxRotation: 0,
                        autoSkip: true,
                        maxTicksLimit: 4
                    },
                    border: { display: false }
                },
                y: {
                    position: 'right', // Move axis to right for easier reading on mobile thumb scroll
                    grid: { color: gridColor, borderDash: [5, 5] },
                    ticks: { color: textColor },
                    border: { display: false }
                }
            }
        }
    });

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            
            const data = await response.json();
            if (data && data.error) throw new Error(data.error);
            
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedDisplay.textContent = `Updated ${new Date().toLocaleTimeString([], {hour: '2-digit', minute:'2-digit'})}`;
                temperatureDisplay.classList.remove('text-danger');
                
                // Update Status Badge
                if(connectionStatus) {
                    connectionStatus.className = "badge bg-success bg-opacity-10 text-success rounded-pill px-3";
                    connectionStatus.textContent = "Live";
                }
            } else {
                throw new Error('Invalid data');
            }
        } catch (error) {
            console.error('Fetch error:', error);
            temperatureDisplay.textContent = '--.-';
            // Only show red text on the value if it's a hard error, otherwise keep visual noise low
            lastUpdatedDisplay.textContent = `Connection Lost`;
            
            if(connectionStatus) {
                connectionStatus.className = "badge bg-danger bg-opacity-10 text-danger rounded-pill px-3";
                connectionStatus.textContent = "Offline";
            }
        }
    }

    async function fetchAndRenderHistory(fromResolutionButton = false) {
        let startTime, endTime, apiResolution, chartTimeUnit;

        if (fromResolutionButton) {
            startDateInput.value = '';
            endDateInput.value = '';
            // Close the collapse if a preset is clicked (Better UX)
            const collapseElement = document.getElementById('customDateCollapse');
            if (collapseElement.classList.contains('show')) {
                const bsCollapse = bootstrap.Collapse.getInstance(collapseElement);
                if(bsCollapse) bsCollapse.hide();
            }
        }

        if (startDateInput.value && endDateInput.value) {
            startTime = new Date(startDateInput.value);
            endTime = new Date(endDateInput.value);
            
            const selectedRes = document.querySelector('input[name="resolution"]:checked').value;
            // Logic mapped from original code
            switch (selectedRes) {
                case 'minute': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'hour': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'day': chartTimeUnit = 'hour'; apiResolution = 'hour'; break;
                case 'month': chartTimeUnit = 'day'; apiResolution = 'day'; break;
                default: chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
            }
        } else {
            const selectedRes = document.querySelector('input[name="resolution"]:checked').value;
            endTime = new Date();
            startTime = new Date();
            apiResolution = selectedRes;

            switch (selectedRes) {
                case 'minute': // 1H
                    startTime.setMinutes(endTime.getMinutes() - 60);
                    chartTimeUnit = 'minute';
                    apiResolution = 'minute';
                    break;
                case 'hour': // 24H
                    startTime.setHours(endTime.getHours() - 24);
                    chartTimeUnit = 'hour'; 
                    apiResolution = 'minute';
                    break;
                case 'day': // 7D
                    startTime.setDate(endTime.getDate() - 7);
                    chartTimeUnit = 'day';
                    apiResolution = 'hour';
                    break;
                case 'month': // 30D
                    startTime.setMonth(endTime.getMonth() - 1);
                    chartTimeUnit = 'day';
                    apiResolution = 'day';
                    break;
            }
            startDateInput.value = formatLocalDateTime(startTime);
            endDateInput.value = formatLocalDateTime(endTime);
        }

        temperatureChart.options.scales.x.time.unit = chartTimeUnit;
        temperatureChart.update('none'); // Update scale silently first

        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            
            const historyData = await response.json();
            if (historyData && historyData.error) throw new Error(historyData.error);

            const labels = historyData.map(d => new Date(d.timestamp * 1000));
            const data = historyData.map(d => d.temperature);

            temperatureChart.data.labels = labels;
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();

        } catch (error) {
            console.error('History fetch error:', error);
        }
    }

    // Init
    fetchTemperature();
    fetchAndRenderHistory();
    setInterval(fetchTemperature, 10000);
    setInterval(fetchAndRenderHistory, 30000);

    // Event Listeners
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', () => fetchAndRenderHistory(true));
    });
    applyDateRangeButton.addEventListener('click', () => fetchAndRenderHistory(false));
});